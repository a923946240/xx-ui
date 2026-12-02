package audit

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/a923946240/xx-ui/v3/internal/database/model"
)

// Collector processes a bounded batch directly from disk. The source log is
// the queue: no unbounded in-memory buffer is introduced into the proxy path.
type Collector struct {
	mu        sync.Mutex
	db        *gorm.DB
	info      os.FileInfo
	path      string
	more      bool
	lastError string
	geo       *Geo
	lastPrune time.Time
}

func NewCollector(db *gorm.DB) *Collector { return &Collector{db: db} }
func (a *Collector) SetGeo(g *Geo)        { a.mu.Lock(); defer a.mu.Unlock(); a.geo = g }
func anchor(f *os.File, offset int64) (string, error) {
	n := min(offset, 128)
	if n <= 0 {
		return "", nil
	}
	b := make([]byte, n)
	_, e := f.ReadAt(b, offset-n)
	if e != nil {
		return "", e
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func (a *Collector) Poll(path string) error {
	return a.PollSource(func() (string, error) { return path, nil })
}

// PollSource does not inspect the runtime config when collection is disabled.
func (a *Collector) PollSource(source func() (string, error)) (err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer func() {
		if err != nil {
			a.lastError = err.Error()
		} else {
			a.lastError = ""
		}
	}()
	a.more = false
	c, err := GetConfig(a.db)
	if err != nil {
		return err
	}
	if time.Since(a.lastPrune) >= time.Minute {
		if err = Prune(a.db, c, time.Now()); err != nil {
			return err
		}
		a.lastPrune = time.Now()
	}
	if !c.Enabled {
		return nil
	}
	path, err := source()
	if err != nil {
		return err
	}
	if path == "" || path == "none" {
		return errors.New("access logging is disabled; configure an unmasked access log in Xray settings")
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("access log unavailable: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("access log is not a regular file")
	}
	identity, err := fileIdentity(f)
	if err != nil {
		return err
	}
	var cur Cursor
	r := a.db.Where("id = ?", 1).Limit(1).Find(&cur)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		h, err := anchor(f, info.Size())
		if err != nil {
			return err
		}
		a.info = info
		a.path = path
		return a.db.Save(&Cursor{ID: 1, Path: path, Identity: identity, Offset: info.Size(), Anchor: h, LastObserved: time.Now().UnixMilli()}).Error
	}
	changed := cur.Identity != identity || cur.Path != path || info.Size() < cur.Offset || a.info != nil && a.path == path && !os.SameFile(a.info, info)
	if !changed {
		h, e := anchor(f, cur.Offset)
		changed = e != nil || h != cur.Anchor
	}
	if changed {
		cur.Offset = 0
		cur.Gaps++
	}
	a.info = info
	a.path = path
	// Identity and anchor checks still run, including same-size replacement.
	// An idle file needs no reader or 512-event batch allocation.
	if !changed && info.Size() == cur.Offset {
		return nil
	}
	if _, err = f.Seek(cur.Offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(f, 16384)
	rows := make([]Event, 0, 512)
	parsed := 0
	for parsed < 512 {
		start := cur.Offset
		consumed := int64(0)
		var line []byte
		long := false
		for {
			part, e := reader.ReadSlice('\n')
			consumed += int64(len(part))
			if consumed <= 16384 {
				line = append(line, part...)
			} else {
				long = true
			}
			if errors.Is(e, bufio.ErrBufferFull) {
				if consumed > 8<<20 {
					return errors.New("oversized unterminated access record")
				}
				continue
			}
			if e == io.EOF {
				cur.Offset = start
				goto done
			}
			if e != nil {
				return e
			}
			break
		}
		cur.Offset += consumed
		parsed++
		if long {
			cur.ParseErrors++
			continue
		}
		event, ok := ParseAccess(string(line))
		if !ok {
			cur.ParseErrors++
			continue
		}
		if event.Inbound == "api" && event.Outbound == "api" {
			continue
		}
		event.ObservedAt = time.Now().UnixMilli()
		if a.geo != nil {
			a.geo.Enrich(&event)
		}
		rows = append(rows, event)
	}
done:
	a.more = parsed >= 512 && cur.Offset < info.Size()
	if parsed == 0 && !changed {
		return nil
	}
	if len(rows) > 0 {
		// One bounded identity lookup per batch, retaining name snapshots for history.
		names := make([]string, 0, len(rows))
		for _, e := range rows {
			if e.Email != "" {
				names = append(names, e.Email)
			}
		}
		type owner struct {
			Id        int
			Email     string
			CreatedAt int64
		}
		var owners []owner
		if a.db.Migrator().HasTable(&model.ClientRecord{}) && len(names) > 0 {
			if e := a.db.Model(&model.ClientRecord{}).Select("id,email,created_at").Where("email IN ?", names).Find(&owners).Error; e != nil {
				return e
			}
		}
		keys := map[string]string{}
		created := map[string]int64{}
		for _, o := range owners {
			keys[o.Email] = fmt.Sprintf("client:%d", o.Id)
			created[o.Email] = o.CreatedAt
		}
		for i := range rows {
			if rows[i].Time >= created[rows[i].Email] {
				rows[i].ClientKey = keys[rows[i].Email]
			}
		}
	}
	cur.Identity = identity
	cur.Path = path
	cur.LastObserved = time.Now().UnixMilli()
	cur.Anchor, err = anchor(f, cur.Offset)
	if err != nil {
		return err
	}
	return a.db.Transaction(func(tx *gorm.DB) error {
		if len(rows) > 0 {
			if e := tx.CreateInBatches(rows, 50).Error; e != nil {
				return e
			}
		}
		if len(rows) > 0 {
			if err := TrimEvents(tx, c.MaxEvents); err != nil {
				return err
			}
		}
		return tx.Save(&cur).Error
	})
}
func (a *Collector) Error() string { a.mu.Lock(); defer a.mu.Unlock(); return a.lastError }

func (a *Collector) Backlogged() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.more }
