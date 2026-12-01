package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAuditPostgres(t *testing.T) {
	dsn := os.Getenv("AUDIT_POSTGRES_TEST_DSN")
	if dsn == "" {
		t.Skip("set AUDIT_POSTGRES_TEST_DSN to a disposable PostgreSQL instance")
	}
	d, e := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	sq, _ := d.DB()
	sq.SetMaxOpenConns(1)
	defer sq.Close()
	schema := fmt.Sprintf("xxui_audit_test_%d", time.Now().UnixNano())
	if e = d.Exec("CREATE SCHEMA " + schema).Error; e != nil {
		t.Fatal(e)
	}
	defer d.Exec("DROP SCHEMA " + schema + " CASCADE")
	if e = d.Exec("SET search_path TO " + schema).Error; e != nil {
		t.Fatal(e)
	}
	for _, m := range Models() {
		if e = d.AutoMigrate(m); e != nil {
			t.Fatal(e)
		}
	}
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.MaxEvents = 2
	d.Save(&cfg)
	now := time.Now().UnixMilli()
	if e = RecordUsage(d, "client:1", "alice", 3, 4, now); e != nil {
		t.Fatal(e)
	}
	if e = RecordUsage(d, "client:1", "renamed", 2, 1, now); e != nil {
		t.Fatal(e)
	}
	u, e := QueryUsage(d, now-60000, now, "")
	if e != nil || len(u) != 1 || u[0].Up != 5 || u[0].Down != 5 {
		t.Fatalf("PG usage %+v %v", u, e)
	}
	accounts, e := QueryAccounts(d, Filter{Since: now - 60000, Until: now, Limit: 50})
	if e != nil || accounts.Total != 1 || accounts.Items[0].Email != "renamed" {
		t.Fatalf("PG accounts %+v %v", accounts, e)
	}
	p := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(p, nil, 0o600)
	c := NewCollector(d)
	if e = c.Poll(p); e != nil {
		t.Fatal(e)
	}
	line := time.Now().Format("2006/01/02 15:04:05.000000") + " from 192.0.2.1:44 accepted tcp:a_b.example:443 [in -> out] email: alice\n"
	os.WriteFile(p, []byte(strings.Repeat(line, 4)), 0o600)
	if e = c.Poll(p); e != nil {
		t.Fatal(e)
	}
	events, e := QueryEvents(d, Filter{Target: "a_b"})
	if e != nil || events.Total != 2 {
		t.Fatalf("PG events %+v %v", events, e)
	}
	var out strings.Builder
	if e = StreamCSV(d, Filter{}, &out); e != nil || !strings.Contains(out.String(), "a_b.example") {
		t.Fatal("PG export", e)
	}
	if e = Prune(d, cfg, time.Now()); e != nil {
		t.Fatal(e)
	}
	t.Log("PostgreSQL schema migration, usage upsert, hourly aggregation, account pagination, collector, retention and CSV passed")
}
