// Package audit collects connection metadata without inspecting payloads.
package audit

import "gorm.io/gorm"

type Event struct {
	ID           uint64 `json:"id" gorm:"primaryKey;autoIncrement"`
	Time         int64  `json:"time" gorm:"index:idx_audit_time;index:idx_audit_client_time,priority:2"`
	ClientKey    string `json:"clientKey" gorm:"size:96;index:idx_audit_client_time,priority:1"`
	Email        string `json:"email" gorm:"size:320;index"`
	SourceIP     string `json:"sourceIp" gorm:"size:128;index"`
	SourcePort   string `json:"sourcePort" gorm:"size:8"`
	TargetHost   string `json:"targetHost" gorm:"size:1024"`
	TargetPort   string `json:"targetPort" gorm:"size:8"`
	Network      string `json:"network" gorm:"size:16"`
	Inbound      string `json:"inbound" gorm:"size:256"`
	Outbound     string `json:"outbound" gorm:"size:256"`
	Outcome      string `json:"outcome" gorm:"size:16"`
	Country      string `json:"country" gorm:"size:128"`
	Region       string `json:"region" gorm:"size:128"`
	City         string `json:"city" gorm:"size:128"`
	ASN          uint   `json:"asn"`
	Organization string `json:"organization" gorm:"size:256"`
	GeoVersion   string `json:"geoVersion" gorm:"size:128"`
	ObservedAt   int64  `json:"observedAt"`
}

func (Event) TableName() string { return "audit_events" }

type Usage struct {
	ID        uint64 `json:"id" gorm:"primaryKey;autoIncrement"`
	ClientKey string `json:"clientKey" gorm:"size:96;uniqueIndex:idx_audit_usage_key,priority:1"`
	Email     string `json:"email" gorm:"size:320"`
	Minute    int64  `json:"minute" gorm:"uniqueIndex:idx_audit_usage_key,priority:2;index"`
	Up        int64  `json:"up"`
	Down      int64  `json:"down"`
}

func (Usage) TableName() string { return "audit_usages" }

type Config struct {
	ID        int  `json:"-" gorm:"primaryKey"`
	Enabled   bool `json:"enabled"`
	EventDays int  `json:"eventDays"`
	MaxEvents int  `json:"maxEvents"`
	UsageDays int  `json:"usageDays"`
}

func (Config) TableName() string { return "audit_configs" }

type Cursor struct {
	ID           int `gorm:"primaryKey"`
	Path         string
	Identity     string
	Offset       int64
	Anchor       string
	LastObserved int64
	ParseErrors  int64
	Gaps         int64
}

func (Cursor) TableName() string { return "audit_cursors" }
func Models() []any              { return []any{&Event{}, &Usage{}, &Config{}, &Cursor{}} }
func DefaultConfig() Config      { return Config{ID: 1, EventDays: 7, MaxEvents: 200000, UsageDays: 30} }

func GetConfig(db *gorm.DB) (Config, error) {
	c := DefaultConfig()
	var stored Config
	r := db.Where("id = ?", 1).Limit(1).Find(&stored)
	if r.Error != nil {
		return c, r.Error
	}
	if r.RowsAffected > 0 {
		c = stored
	}
	return c, nil
}
