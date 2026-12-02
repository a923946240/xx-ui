package service

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/a923946240/xx-ui/v3/internal/audit"
	"github.com/a923946240/xx-ui/v3/internal/config"
	"github.com/a923946240/xx-ui/v3/internal/database"
	"github.com/a923946240/xx-ui/v3/internal/database/model"
	"github.com/a923946240/xx-ui/v3/internal/logger"
	"github.com/a923946240/xx-ui/v3/internal/xray"
)

var auditState struct {
	sync.Mutex
	db        *gorm.DB
	collector *audit.Collector
	geo       *audit.Geo
}
var auditUsageFailure atomic.Int64

func AuditRuntime() (*audit.Collector, *audit.Geo) {
	auditState.Lock()
	defer auditState.Unlock()
	db := database.GetDB()
	if auditState.db != db {
		auditState.db = db
		auditState.geo = audit.NewGeo(filepath.Join(config.GetDBFolderPath(), "audit-geo"))
		auditState.collector = audit.NewCollector(db)
		auditState.collector.SetGeo(auditState.geo)
	}
	return auditState.collector, auditState.geo
}

func PollAudit() {
	c, _ := AuditRuntime()
	var path string
	var sourceErr error
	resolved := false
	source := func() (string, error) {
		if !resolved {
			path, sourceErr = xray.GetAccessLogPath()
			resolved = true
		}
		return path, sourceErr
	}
	deadline := time.Now().Add(time.Second)
	for i := 0; i < 16; i++ {
		if c.PollSource(source) != nil || !c.Backlogged() || time.Now().After(deadline) {
			break
		}
	}
}

func AuditStatus() (map[string]any, error) {
	db := database.GetDB()
	cfg, err := audit.GetConfig(db)
	if err != nil {
		return nil, err
	}
	c, g := AuditRuntime()
	var cur audit.Cursor
	if err = db.Where("id = ?", 1).Limit(1).Find(&cur).Error; err != nil {
		return nil, err
	}
	var count int64
	if err = db.Model(&audit.Event{}).Count(&count).Error; err != nil {
		return nil, err
	}
	var expired int64
	if err = db.Model(&audit.Event{}).Where("time < ?", time.Now().AddDate(0, 0, -cfg.EventDays).UnixMilli()).Count(&expired).Error; err != nil {
		return nil, err
	}
	p, mask, logErr := xray.GetAccessLogSettings()
	logError := ""
	if logErr != nil {
		logError = logErr.Error()
	}
	template, err := (&SettingService{}).GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	var backlog int64
	if st, e := os.Stat(p); e == nil {
		backlog = max(0, st.Size()-cur.Offset)
	}
	var size int64
	if !database.IsPostgres() {
		for _, p := range []string{config.GetDBPath(), config.GetDBPath() + "-wal"} {
			if st, e := os.Stat(p); e == nil {
				size += st.Size()
			}
		}
	}
	return map[string]any{"config": cfg, "lastObserved": cur.LastObserved, "parseErrors": cur.ParseErrors, "gaps": cur.Gaps, "error": c.Error(), "usageWriteFailures": auditUsageFailure.Load(), "geo": g.Status(), "coverage": "local-xray", "events": count, "pendingDelete": max(expired, count-int64(cfg.MaxEvents)), "backlogBytes": backlog, "databaseBytes": size, "logEnabled": p != "" && p != "none", "logError": logError, "logMasked": mask != "", "templateRevision": XrayTemplateETag(template)}, nil
}

// The audit savepoint isolates best-effort metadata from durable accounting:
// losing audit storage must never lose the core's already-reset traffic delta.
func recordClientAuditUsage(tx *gorm.DB, clients []*xray.ClientTraffic, delta map[string]*xray.ClientTraffic, now int64) {
	names := make([]string, 0, len(clients))
	for _, ct := range clients {
		if d := delta[ct.Email]; d != nil && (d.Up > 0 || d.Down > 0) {
			names = append(names, ct.Email)
		}
	}
	if len(names) == 0 {
		return
	}
	var err error
	if err = tx.SavePoint("audit_usage").Error; err != nil {
		auditUsageFailure.Add(1)
		return
	}
	err = func() error {
		cfg, e := audit.GetConfig(tx)
		if e != nil {
			return e
		}
		if !cfg.Enabled {
			return nil
		}
		var owners []model.ClientRecord
		for start := 0; start < len(names); start += 500 {
			var batch []model.ClientRecord
			if e := tx.Select("id,email").Where("email IN ?", names[start:min(start+500, len(names))]).Find(&batch).Error; e != nil {
				return e
			}
			owners = append(owners, batch...)
		}
		keys := map[string]string{}
		for _, v := range owners {
			keys[v.Email] = fmt.Sprintf("client:%d", v.Id)
		}
		for _, ct := range clients {
			d := delta[ct.Email]
			if d == nil {
				continue
			}
			key := keys[ct.Email]
			if key == "" {
				key = fmt.Sprintf("traffic:%d", ct.Id)
			}
			if e := audit.AddUsage(tx, key, ct.Email, max(0, d.Up), max(0, d.Down), now); e != nil {
				return e
			}
		}
		return nil
	}()
	if err != nil {
		_ = tx.RollbackTo("audit_usage").Error
		auditUsageFailure.Add(1)
		logger.Warning("audit usage write failed; accounting retained")
	}
	// Release even after rollback; supported by SQLite and PostgreSQL.
	_ = tx.Exec("RELEASE SAVEPOINT audit_usage").Error
}
