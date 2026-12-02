package xray

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAccessLogSettingsCaseAndReadError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	if _, _, err := GetAccessLogSettings(); err == nil {
		t.Fatal("missing runtime configuration accepted")
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"Log":{"Access":"/tmp/example.log","MaskAddress":"full"},"outbounds":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path, mask, err := GetAccessLogSettings()
	if err != nil || path != "/tmp/example.log" || mask != "full" {
		t.Fatalf("%s %s %v", path, mask, err)
	}
}

func TestAccessLogGlobalNone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XUI_BIN_FOLDER", dir)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"log":{"access":"/tmp/example.log","loglevel":"NONE"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := GetAccessLogPath()
	if err != nil || path != "none" {
		t.Fatalf("global log disable ignored: %s %v", path, err)
	}
}

func BenchmarkAccessLogConfig(b *testing.B) {
	dir := b.TempDir()
	b.Setenv("XUI_BIN_FOLDER", dir)
	data := `{"log":{"access":"/tmp/access.log"},"outbounds":[` + strings.TrimSuffix(strings.Repeat(`{"tag":"example","settings":{"servers":[{"address":"example.invalid","port":443}]}},`, 5000), ",") + `]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if p, err := GetAccessLogPath(); err != nil || p != "/tmp/access.log" {
			b.Fatalf("%s %v", p, err)
		}
	}
}
