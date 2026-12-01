package service

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/a923946240/xx-ui/v3/internal/audit"
	"github.com/a923946240/xx-ui/v3/internal/database"
	"github.com/a923946240/xx-ui/v3/internal/database/dbtest"
	"github.com/a923946240/xx-ui/v3/internal/database/model"
	"github.com/a923946240/xx-ui/v3/internal/xray"
)

func TestAuditUsageKeepsStableAccountAndAccounting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	db := database.GetDB()
	cfg := audit.DefaultConfig()
	cfg.Enabled = true
	db.Save(&cfg)
	cr := model.ClientRecord{Email: "alice"}
	db.Create(&cr)
	ct := xray.ClientTraffic{Email: "alice"}
	db.Create(&ct)
	svc := InboundService{}
	apply := func(email string, up int64) {
		t.Helper()
		err := db.Transaction(func(tx *gorm.DB) error {
			return svc.addClientTraffic(tx, []*xray.ClientTraffic{{Email: email, Up: up, Down: 2}}, true)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	apply("alice", 10)
	db.Model(&cr).Update("email", "renamed")
	db.Model(&ct).Update("email", "renamed")
	apply("renamed", 3)
	var u []audit.Usage
	db.Find(&u)
	if len(u) != 1 || u[0].Up != 13 {
		t.Fatalf("bad usage %+v", u)
	}
	// An audit write failure must not roll back already measured accounting.
	db.Migrator().DropTable(&audit.Usage{})
	apply("renamed", 7)
	var total xray.ClientTraffic
	db.First(&total, ct.Id)
	if total.Up != 20 {
		t.Fatalf("lost accounting: %d", total.Up)
	}
}

func TestAuditCollectorUsesActualClientsAndRejectsOldReusedName(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	db := database.GetDB()
	cfg := audit.DefaultConfig()
	cfg.Enabled = true
	db.Save(&cfg)
	now := time.Now().UnixMilli()
	owner := model.ClientRecord{Email: "alice", CreatedAt: now - 60000}
	db.Create(&owner)
	p := filepath.Join(dir, "access.log")
	os.WriteFile(p, nil, 0o600)
	c := audit.NewCollector(db)
	c.Poll(p)
	line := time.UnixMilli(now).Format("2006/01/02 15:04:05.000000") + " from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: alice\n"
	os.WriteFile(p, []byte(line), 0o600)
	if e := c.Poll(p); e != nil {
		t.Fatal(e)
	}
	var event audit.Event
	db.First(&event)
	if event.ClientKey != fmt.Sprintf("client:%d", owner.Id) {
		t.Fatalf("missing actual client identity: %+v", event)
	}
	db.Delete(&owner)
	newOwner := model.ClientRecord{Email: "alice", CreatedAt: now + 60000}
	db.Create(&newOwner)
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	f.WriteString(line)
	f.Close()
	c.Poll(p)
	var last audit.Event
	db.Order("id DESC").First(&last)
	if last.ClientKey != "" {
		t.Fatal("old backlog assigned to new same-name account")
	}
}

func TestNativeTrafficExcludedFromXrayAudit(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	db := database.GetDB()
	cfg := audit.DefaultConfig()
	cfg.Enabled = true
	db.Save(&cfg)
	db.Create(&xray.ClientTraffic{Email: "native"})
	if err := db.Transaction(func(tx *gorm.DB) error {
		return (&InboundService{}).addClientTraffic(tx, []*xray.ClientTraffic{{Email: "native", Up: 5, Down: 6}})
	}); err != nil {
		t.Fatal(err)
	}
	var count int64
	db.Model(&audit.Usage{}).Count(&count)
	if count != 0 {
		t.Fatal("native traffic included in local-xray audit")
	}
}
