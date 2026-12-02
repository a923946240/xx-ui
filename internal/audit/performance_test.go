package audit

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDisabledCollectorDoesNotResolveSource(t *testing.T) {
	c := NewCollector(testDB(t))
	calls := 0
	if err := c.PollSource(func() (string, error) { calls++; return "", errors.New("source must not be read") }); err != nil || calls != 0 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func BenchmarkCollectorIdle(b *testing.B) {
	d := testDB(b)
	cfg := DefaultConfig()
	cfg.Enabled = true
	if err := d.Save(&cfg).Error; err != nil {
		b.Fatal(err)
	}
	p := filepath.Join(b.TempDir(), "access.log")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		b.Fatal(err)
	}
	c := NewCollector(d)
	if err := c.Poll(p); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := c.Poll(p); err != nil {
			b.Fatal(err)
		}
	}
}

func TestGeoLoadsOnlyWhenUsed(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "city.mmdb"), []byte("invalid"), 0o600); err != nil {
		t.Fatal(err)
	}
	g := NewGeo(dir)
	if len(g.errors) != 0 {
		t.Fatal("constructor read position database before it was needed")
	}
	if g.Status()["cityError"] == "" {
		t.Fatal("loading error was hidden")
	}
}
