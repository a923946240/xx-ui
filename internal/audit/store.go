package audit

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Filter struct {
	Since     int64  `form:"since"`
	Until     int64  `form:"until"`
	Email     string `form:"email"`
	SourceIP  string `form:"sourceIp"`
	Target    string `form:"target"`
	Inbound   string `form:"inbound"`
	Outbound  string `form:"outbound"`
	Outcome   string `form:"outcome"`
	ClientKey string `form:"clientKey"`
	Page      int    `form:"page"`
	Limit     int    `form:"limit"`
}

func (f Filter) Validate() error {
	if f.Since < 0 || f.Until < 0 || f.Until > 0 && f.Until < f.Since || f.Page < 0 || f.Page > 100000 || f.Limit < 0 || f.Limit > 50000 {
		return errors.New("invalid audit range or pagination")
	}
	for _, s := range []string{f.Email, f.SourceIP, f.Target, f.Inbound, f.Outbound, f.Outcome, f.ClientKey} {
		if len(s) > 1024 {
			return errors.New("audit filter is too long")
		}
	}
	return nil
}

func filtered(db *gorm.DB, f Filter) *gorm.DB {
	q := db.Model(&Event{})
	if f.Since > 0 {
		q = q.Where("time >= ?", f.Since)
	}
	if f.Until > 0 {
		q = q.Where("time <= ?", f.Until)
	}
	for k, v := range map[string]string{"email": f.Email, "source_ip": f.SourceIP, "inbound": f.Inbound, "outbound": f.Outbound, "outcome": f.Outcome, "client_key": f.ClientKey} {
		if v != "" {
			q = q.Where(k+" = ?", v)
		}
	}
	if f.Target != "" {
		q = q.Where("LOWER(target_host) LIKE ? ESCAPE '\\'", "%"+strings.ToLower(strings.NewReplacer("%", "\\%", "_", "\\_").Replace(f.Target))+"%")
	}
	return q
}

type EventPage struct {
	Items     []Event `json:"items"`
	Total     int64   `json:"total"`
	UniqueIPs int64   `json:"uniqueIps"`
}

func QueryEvents(db *gorm.DB, f Filter) (EventPage, error) {
	r := EventPage{Items: []Event{}}
	if err := f.Validate(); err != nil {
		return r, err
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Limit < 1 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	q := filtered(db, f)
	if err := q.Count(&r.Total).Error; err != nil {
		return r, err
	}
	if err := filtered(db, f).Distinct("source_ip").Count(&r.UniqueIPs).Error; err != nil {
		return r, err
	}
	err := filtered(db, f).Order("id DESC").Offset((f.Page - 1) * f.Limit).Limit(f.Limit).Find(&r.Items).Error
	return r, err
}

// CSVExportCount and StreamCSV use bounded memory even for a full 50k export.
func CSVExportCount(db *gorm.DB, f Filter) (int64, error) {
	if err := f.Validate(); err != nil {
		return 0, err
	}
	var n int64
	err := filtered(db, f).Count(&n).Error
	return n, err
}

func StreamCSV(db *gorm.DB, f Filter, w io.Writer) error {
	if err := f.Validate(); err != nil {
		return err
	}
	rows, err := filtered(db, f).Order("id DESC").Limit(50000).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	writer := csv.NewWriter(w)
	if err = writer.Write(csvHeader); err != nil {
		return err
	}
	for rows.Next() {
		var e Event
		if err = db.ScanRows(rows, &e); err != nil {
			return err
		}
		if err = writer.Write(eventCSVRow(e)); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	writer.Flush()
	return writer.Error()
}

// RecordUsage consumes deltas from the existing accounting transaction, never
// calls the core, and never derives a delta from resettable cumulative totals.
func RecordUsage(db *gorm.DB, key, email string, up, down, now int64) error {
	if up < 0 || down < 0 {
		return errors.New("negative audit usage")
	}
	if up == 0 && down == 0 {
		return nil
	}
	c, err := GetConfig(db)
	if err != nil {
		return err
	}
	if !c.Enabled {
		return nil
	}
	return AddUsage(db, key, email, up, down, now)
}

// AddUsage is called after the batch has checked collection is enabled.
func AddUsage(db *gorm.DB, key, email string, up, down, now int64) error {
	if up < 0 || down < 0 {
		return errors.New("negative audit usage")
	}
	if up == 0 && down == 0 {
		return nil
	}
	u := Usage{ClientKey: key, Email: bounded(email, 320), Minute: now / 60000 * 60000, Up: up, Down: down}
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "client_key"}, {Name: "minute"}}, DoUpdates: clause.Assignments(map[string]any{"up": gorm.Expr("CASE WHEN audit_usages.up > 9223372036854775807 - ? THEN 9223372036854775807 ELSE audit_usages.up + ? END", up, up), "down": gorm.Expr("CASE WHEN audit_usages.down > 9223372036854775807 - ? THEN 9223372036854775807 ELSE audit_usages.down + ? END", down, down), "email": u.Email})}).Create(&u).Error
}

func SaveConfig(db *gorm.DB, c Config, confirm bool) error {
	if c.EventDays < 1 || c.EventDays > 365 || c.UsageDays < 1 || c.UsageDays > 365 || c.MaxEvents < 1000 || c.MaxEvents > 2000000 {
		return errors.New("audit retention is outside supported limits")
	}
	old, err := GetConfig(db)
	if err != nil {
		return err
	}
	if !confirm && (c.EventDays < old.EventDays || c.UsageDays < old.UsageDays || c.MaxEvents < old.MaxEvents) {
		return errors.New("confirm history deletion before lowering retention")
	}
	c.ID = 1
	return db.Transaction(func(tx *gorm.DB) error {
		if c.Enabled && !old.Enabled {
			if err := tx.Where("id = ?", 1).Delete(&Cursor{}).Error; err != nil {
				return err
			}
		}
		return tx.Save(&c).Error
	})
}

func Prune(db *gorm.DB, c Config, now time.Time) error {
	// One bounded batch per call. Additional work is visible until the next tick.
	var ids []uint64
	if err := db.Model(&Event{}).Where("time < ?", now.AddDate(0, 0, -c.EventDays).UnixMilli()).Order("id").Limit(2000).Pluck("id", &ids).Error; err != nil {
		return err
	}
	if len(ids) > 0 {
		if err := db.Where("id IN ?", ids).Delete(&Event{}).Error; err != nil {
			return err
		}
	}
	if err := TrimEvents(db, c.MaxEvents); err != nil {
		return err
	}
	var uids []uint64
	if err := db.Model(&Usage{}).Where("minute < ?", now.AddDate(0, 0, -c.UsageDays).UnixMilli()).Order("id").Limit(2000).Pluck("id", &uids).Error; err != nil {
		return err
	}
	if len(uids) > 0 {
		return db.Where("id IN ?", uids).Delete(&Usage{}).Error
	}
	return nil
}

type UsagePoint struct {
	ClientKey string `json:"clientKey"`
	Email     string `json:"email"`
	Minute    int64  `json:"minute"`
	Up        int64  `json:"up"`
	Down      int64  `json:"down"`
}

func QueryUsage(db *gorm.DB, since, until int64, key string) ([]UsagePoint, error) {
	if since < 0 || until < since || until-since > 366*86400000 {
		return nil, fmt.Errorf("invalid usage range")
	}
	q := db.Model(&Usage{}).Where("minute >= ? AND minute <= ?", since, until)
	if key != "" {
		q = q.Where("client_key = ?", key)
	}
	// Hour buckets cap chart cost; account totals use the same selected interval.
	var rows []UsagePoint
	err := q.Select("(minute / 3600000) * 3600000 AS minute, SUM(up) AS up, SUM(down) AS down").Group("(minute / 3600000)").Order("minute DESC").Limit(10001).Scan(&rows).Error
	if len(rows) > 10000 {
		return nil, errors.New("too many usage buckets; select one client or a shorter range")
	}
	if rows == nil {
		rows = []UsagePoint{}
	}
	for i := range rows {
		rows[i].ClientKey = key
	}
	return rows, err
}

func TrimEvents(db *gorm.DB, maxEvents int) error {
	var ids []uint64
	var pivot Event
	r := db.Order("id DESC").Offset(maxEvents).Limit(1).Find(&pivot)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected > 0 {
		ids = nil
		if err := db.Model(&Event{}).Where("id <= ?", pivot.ID).Order("id").Limit(2000).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := db.Where("id IN ?", ids).Delete(&Event{}).Error; err != nil {
				return err
			}
		}
	}

	return nil
}

type AccountUsage struct {
	Key   string `json:"key"`
	Email string `json:"email"`
	Up    int64  `json:"up"`
	Down  int64  `json:"down"`
	Last  int64  `json:"last"`
}
type AccountPage struct {
	Items []AccountUsage `json:"items"`
	Total int64          `json:"total"`
}

func QueryAccounts(db *gorm.DB, f Filter) (AccountPage, error) {
	r := AccountPage{Items: []AccountUsage{}}
	if err := f.Validate(); err != nil {
		return r, err
	}
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Limit < 1 {
		f.Limit = 50
	}
	if f.Limit > 200 {
		f.Limit = 200
	}
	q := func() *gorm.DB {
		d := db.Model(&Usage{})
		if f.Since > 0 {
			d = d.Where("minute >= ?", f.Since)
		}
		if f.Until > 0 {
			d = d.Where("minute <= ?", f.Until)
		}
		return d
	}
	grouped := q().Select("client_key, SUM(up) AS up, SUM(down) AS down, MAX(minute) AS last").Group("client_key")
	joined := func() *gorm.DB {
		r := db.Table("(?) AS a", grouped).Joins("JOIN audit_usages u ON u.client_key = a.client_key AND u.minute = a.last")
		if f.Email != "" {
			r = r.Where("LOWER(u.email) LIKE ?", "%"+strings.ToLower(f.Email)+"%")
		}
		return r
	}
	if err := joined().Count(&r.Total).Error; err != nil {
		return r, err
	}
	err := joined().Select("a.client_key AS key, u.email, a.up, a.down, a.last").Order("a.down DESC, a.up DESC, a.client_key").Offset((f.Page - 1) * f.Limit).Limit(f.Limit).Scan(&r.Items).Error
	return r, err
}
