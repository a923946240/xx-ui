package audit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func testDB(t testing.TB) *gorm.DB {
	t.Helper()
	d, e := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "audit.db")), &gorm.Config{})
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range Models() {
		if e = d.AutoMigrate(m); e != nil {
			t.Fatal(e)
		}
	}
	sq, _ := d.DB()
	t.Cleanup(func() { sq.Close() })
	return d
}

func TestCollectResumeAndTruncate(t *testing.T) {
	d := testDB(t)
	c := DefaultConfig()
	c.Enabled = true
	d.Save(&c)
	path := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(path, []byte("old ignored\n"), 0o600)
	a := NewCollector(d)
	if e := a.Poll(path); e != nil {
		t.Fatal(e)
	}
	appendLine := func(s string) {
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
		defer f.Close()
		f.WriteString(s)
	}
	line := time.Now().Format("2006/01/02 15:04:05") + ".123456 from 192.0.2.1:4567 accepted tcp:example.com:443 [ss -> sg] email: alice\n"
	appendLine(line)
	if e := a.Poll(path); e != nil {
		t.Fatal(e)
	}
	b := NewCollector(d)
	if e := b.Poll(path); e != nil {
		t.Fatal(e)
	}
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 1 {
		t.Fatalf("duplicates %d", n)
	}
	os.WriteFile(path, []byte(line), 0o600)
	if e := b.Poll(path); e != nil {
		t.Fatal(e)
	}
	d.Model(&Event{}).Count(&n)
	if n != 2 {
		t.Fatalf("truncate lost %d", n)
	}
}

func TestUsageAndRetention(t *testing.T) {
	d := testDB(t)
	c := DefaultConfig()
	c.Enabled = true
	c.MaxEvents = 2
	d.Save(&c)
	now := time.Now().UnixMilli()
	for i := 0; i < 5; i++ {
		d.Create(&Event{Time: now, Email: "alice"})
	}
	if e := RecordUsage(d, "client:1", "alice", 12, 18, now); e != nil {
		t.Fatal(e)
	}
	RecordUsage(d, "client:1", "renamed", 3, 2, now)
	RecordUsage(d, "client:2", "alice", 9, 9, now)
	var u []Usage
	d.Order("client_key").Find(&u)
	if len(u) != 2 || u[0].Up != 15 || u[0].Down != 20 {
		t.Fatalf("usage %+v", u)
	}
	if e := Prune(d, c, time.Now()); e != nil {
		t.Fatal(e)
	}
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 2 {
		t.Fatal(n)
	}
	r, e := QueryEvents(d, Filter{Email: "alice", Limit: 1, Page: 1})
	if e != nil || len(r.Items) != 1 || r.Total != 2 {
		t.Fatalf("%+v %v", r, e)
	}
}

func TestFilterLiteralWildcard(t *testing.T) {
	d := testDB(t)
	d.Create(&Event{TargetHost: "a_b.example"})
	d.Create(&Event{TargetHost: "axb.example"})
	r, e := QueryEvents(d, Filter{Target: "a_b"})
	if e != nil || r.Total != 1 {
		t.Fatalf("%+v %v", r, e)
	}
}

func TestCollectorRetriesAtomicBatchAndPartialLines(t *testing.T) {
	d := testDB(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	d.Save(&cfg)
	path := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(path, nil, 0o600)
	a := NewCollector(d)
	a.Poll(path)
	line := time.Now().Format("2006/01/02 15:04:05") + " from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: alice"
	os.WriteFile(path, []byte(line), 0o600)
	a.Poll(path)
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 0 {
		t.Fatal("partial line was committed")
	}
	os.WriteFile(path, []byte(line+"\n"), 0o600)
	d.Callback().Create().Before("gorm:create").Register("audit_test_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_events" {
			tx.AddError(os.ErrPermission)
		}
	})
	if e := a.Poll(path); e == nil {
		t.Fatal("write failure hidden")
	}
	d.Callback().Create().Remove("audit_test_failure")
	if e := a.Poll(path); e != nil {
		t.Fatal(e)
	}
	a.Poll(path)
	d.Model(&Event{}).Count(&n)
	if n != 1 {
		t.Fatalf("retry duplicated or lost records: %d", n)
	}
}

func TestCollectorRotationAcrossRestartWithIdenticalPrefix(t *testing.T) {
	d := testDB(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	d.Save(&cfg)
	path := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(path, nil, 0o600)
	a := NewCollector(d)
	a.Poll(path)
	line := time.Now().Format("2006/01/02 15:04:05") + " from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: alice\n"
	os.WriteFile(path, []byte(line), 0o600)
	a.Poll(path)
	os.Rename(path, path+".old")
	os.WriteFile(path, []byte(line+line), 0o600)
	a = NewCollector(d)
	if e := a.Poll(path); e != nil {
		t.Fatal(e)
	}
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 3 {
		t.Fatalf("rotation silently lost records: %d", n)
	}
}

func TestCollectorBoundsRowsDuringCollection(t *testing.T) {
	d := testDB(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	cfg.MaxEvents = 2
	d.Save(&cfg)
	p := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(p, nil, 0o600)
	c := NewCollector(d)
	c.Poll(p)
	line := time.Now().Format("2006/01/02 15:04:05") + " from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: alice\n"
	os.WriteFile(p, []byte(line+line+line+line), 0o600)
	c.Poll(p)
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 2 {
		t.Fatalf("collection exceeds cap: %d", n)
	}
}

func TestUsageAllAccountsIsBoundedAndAccountsPage(t *testing.T) {
	d := testDB(t)
	now := time.Now().UnixMilli() / 3600000 * 3600000
	var rows []Usage
	for a := 0; a < 420; a++ {
		for h := 0; h < 24; h++ {
			rows = append(rows, Usage{ClientKey: fmt.Sprintf("client:%d", a), Email: fmt.Sprintf("user-%d", a), Minute: now - int64(h)*3600000, Up: 1, Down: 2})
		}
	}
	if e := d.CreateInBatches(rows, 100).Error; e != nil {
		t.Fatal(e)
	}
	v, e := QueryUsage(d, now-86400000, now, "")
	if e != nil || len(v) != 24 {
		t.Fatalf("global trend not bounded: %d %v", len(v), e)
	}
	accounts, e := QueryAccounts(d, Filter{Since: now - 86400000, Until: now, Limit: 50, Page: 1})
	if e != nil || accounts.Total != 420 || len(accounts.Items) != 50 {
		t.Fatalf("accounts %+v %v", accounts, e)
	}
}

func TestAuditBatchVolume(t *testing.T) {
	d := testDB(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	d.Save(&cfg)
	p := filepath.Join(t.TempDir(), "access.log")
	os.WriteFile(p, nil, 0o600)
	c := NewCollector(d)
	c.Poll(p)
	line := time.Now().Format("2006/01/02 15:04:05.000000") + " from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: volume\n"
	os.WriteFile(p, []byte(strings.Repeat(line, 5000)), 0o600)
	start := time.Now()
	polls := 0
	for {
		polls++
		if e := c.Poll(p); e != nil {
			t.Fatal(e)
		}
		if !c.Backlogged() {
			break
		}
		if polls > 20 {
			t.Fatal("unbounded backlog")
		}
	}
	var n int64
	d.Model(&Event{}).Count(&n)
	if n != 5000 {
		t.Fatalf("lost %d", n)
	}
	t.Logf("5000 access records, %d bounded polls, elapsed %s", polls, time.Since(start))
	cfg.MaxEvents = 1000
	for i := 0; i < 3; i++ {
		if e := Prune(d, cfg, time.Now()); e != nil {
			t.Fatal(e)
		}
	}
	d.Model(&Event{}).Count(&n)
	if n != 1000 {
		t.Fatal(n)
	}
}
