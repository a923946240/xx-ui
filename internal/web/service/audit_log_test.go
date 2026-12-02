package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"github.com/a923946240/xx-ui/v3/internal/database"
	"github.com/a923946240/xx-ui/v3/internal/database/dbtest"
	"github.com/a923946240/xx-ui/v3/internal/xray"
)

func TestAuditLogRepairBacksUpAndPreservesRoutes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", filepath.Join(dir, "logs"))
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	s := &XraySettingService{}
	before := `{"log":{"access":"none","maskAddress":"full","loglevel":"warning"},"routing":{"rules":[]},"outbounds":[]}`
	if err := s.saveSetting("xrayTemplateConfig", before); err != nil {
		t.Fatal(err)
	}
	if _, err := saveAuditAccessLog(""); err == nil {
		t.Fatal("empty revision accepted")
	}
	if _, err := saveAuditAccessLog(`"stale"`); !errors.Is(err, ErrXrayTemplateChanged) {
		t.Fatalf("%v", err)
	}
	result, err := saveAuditAccessLog(XrayTemplateETag(before))
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(result.Backup)
	if err != nil || string(b) != before {
		t.Fatalf("backup: %v", err)
	}
	info, _ := os.Stat(result.Backup)
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatal("backup is not private")
	}
	after, _ := s.GetXrayConfigTemplate()
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(after), &root); err != nil {
		t.Fatal(err)
	}
	if string(root["routing"]) != `{"rules":[]}` || string(root["outbounds"]) != `[]` {
		t.Fatal("non-log sections changed")
	}
	var log map[string]string
	_ = json.Unmarshal(root["log"], &log)
	if log["access"] != filepath.Join(dir, "logs", "access.log") || log["maskAddress"] != "" || log["loglevel"] != "warning" {
		t.Fatalf("%v", log)
	}
	// An existing custom path is retained on subsequent repair.
	log["access"] = filepath.Join(dir, "logs", "custom.log")
	if err := os.WriteFile(log["access"], []byte("existing masked record\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(log)
	root["log"] = raw
	raw, _ = json.Marshal(root)
	if err := s.saveSetting("xrayTemplateConfig", string(raw)); err != nil {
		t.Fatal(err)
	}
	result, err = saveAuditAccessLog(XrayTemplateETag(string(raw)))
	if err != nil || result.Path != log["access"] {
		t.Fatalf("%+v %v", result, err)
	}
	info, err = os.Stat(log["access"])
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal("existing shared log permissions were not secured")
	}
	data, err := os.ReadFile(log["access"])
	if err != nil || string(data) != "existing masked record\n" {
		t.Fatal("existing log was truncated")
	}
}

func TestAuditLogRepairCaseVariantsAndStoppedCore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	t.Setenv("XUI_LOG_FOLDER", filepath.Join(dir, "logs"))
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	restore := SetXrayProcessForTest(nil)
	defer restore()
	s := &XraySettingService{}
	before := `{"Log":{"Access":"custom.log","MaskAddress":"full","loglevel":"warning"},"outbounds":[]}`
	if err := s.saveSetting("xrayTemplateConfig", before); err != nil {
		t.Fatal(err)
	}
	r, err := ConfigureAuditAccessLog(XrayTemplateETag(before))
	if err != nil || r.Applied || r.Path != "custom.log" {
		t.Fatalf("%+v %v", r, err)
	}
	after, _ := s.GetXrayConfigTemplate()
	var root map[string]json.RawMessage
	_ = json.Unmarshal([]byte(after), &root)
	var log map[string]json.RawMessage
	_ = json.Unmarshal(root["log"], &log)
	if _, ok := log["MaskAddress"]; ok {
		t.Fatal("mask alias survived")
	}
	if _, ok := root["Log"]; ok {
		t.Fatal("log alias survived")
	}
}

func TestAuditLogRepairRealXray(t *testing.T) {
	bin := os.Getenv("XRAY_E2E_BINARY")
	if bin == "" || runtime.GOOS != "linux" {
		t.Skip("set XRAY_E2E_BINARY for isolated native Linux core test")
	}
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	t.Setenv("XUI_BIN_FOLDER", filepath.Join(dir, "bin"))
	t.Setenv("XUI_LOG_FOLDER", filepath.Join(dir, "logs"))
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(xray.GetBinaryPath(), data, 0o700); err != nil {
		t.Fatal(err)
	}
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	restore := SetXrayProcessForTest(nil)
	oldStopped := isManuallyStopped.Load()
	oldRestart := isNeedXrayRestart.Load()
	t.Cleanup(func() {
		if p := currentXrayProcess(); p != nil {
			_ = p.Stop()
		}
		restore()
		isManuallyStopped.Store(oldStopped)
		isNeedXrayRestart.Store(oldRestart)
	})
	s := &XraySettingService{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	apiListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	apiPort := apiListener.Addr().(*net.TCPAddr).Port
	_ = apiListener.Close()
	_ = listener.Close()
	before := fmt.Sprintf(`{"log":{"access":"none","loglevel":"none"},"api":{"tag":"api","services":["StatsService"]},"stats":{},"inbounds":[{"listen":"127.0.0.1","port":%d,"protocol":"socks","tag":"audit-log-test","settings":{"auth":"noauth"}},{"listen":"127.0.0.1","port":%d,"protocol":"tunnel","tag":"api","settings":{"rewriteAddress":"127.0.0.1"}}],"outbounds":[{"protocol":"freedom","tag":"direct"}],"routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"}]}}`, port, apiPort)
	if err = s.saveSetting("xrayTemplateConfig", before); err != nil {
		t.Fatal(err)
	}
	if err = (&XrayService{}).RestartXray(true); err != nil {
		t.Fatal(err)
	}
	r, err := ConfigureAuditAccessLog(XrayTemplateETag(before))
	if err != nil || !r.Applied {
		t.Fatalf("%+v %v", r, err)
	}
	path, mask, err := xray.GetAccessLogSettings()
	if err != nil || path != r.Path || mask != "" {
		t.Fatalf("unexpected running log settings: %s %s %v", path, mask, err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
	defer target.Close()
	dialer, err := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", port), nil, &net.Dialer{Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, dialErr := dialer.Dial("tcp", target.Listener.Addr().String())
		if dialErr == nil {
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			_, _ = io.WriteString(conn, "GET / HTTP/1.0\r\nHost: localhost\r\n\r\n")
			_, _ = io.Copy(io.Discard, conn)
			_ = conn.Close()
		}
		data, readErr := os.ReadFile(path)
		if readErr == nil && bytes.Contains(data, []byte("127.0.0.1:")) && bytes.Contains(data, []byte("accepted")) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no unmasked access record after local request: dial=%v read=%v", dialErr, readErr)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Log("real Xray restarted with unmasked file logging; backup and running configuration verified")
	current, _ := s.GetXrayConfigTemplate()
	if err = s.saveSetting("xrayTemplateConfig", current+" "); err != nil {
		t.Fatal(err)
	}
	if err = waitForAuditLog(r, time.Second); !errors.Is(err, ErrXrayTemplateChanged) {
		t.Fatalf("concurrent template edit not detected: %v", err)
	}
}

func TestAuditLogFileRefusesLinksAndDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := secureAuditLogFile(dir); err == nil {
		t.Fatal("directory accepted as log")
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink unavailable")
	}
	if err := secureAuditLogFile(link); err == nil {
		t.Fatal("symlink accepted as log")
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "keep" {
		t.Fatal("symlink target changed")
	}
}

func TestAuditStatusDoesNotCallMissingConfigDisabledLogging(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dir)
	t.Setenv("XUI_BIN_FOLDER", dir)
	dbtest.InitDB(t, filepath.Join(dir, "x-ui.db"))
	if database.GetDB() == nil {
		t.Fatal("no database")
	}
	s, err := AuditStatus()
	if err != nil {
		t.Fatal(err)
	}
	if message, ok := s["logError"].(string); !ok || message == "" {
		t.Fatal("missing config misreported as disabled access log")
	}
}
