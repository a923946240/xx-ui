package audit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGeoRejectsInvalidAndPrivate(t *testing.T) {
	g := NewGeo(t.TempDir())
	if err := g.Install("city", []byte("bad")); err == nil {
		t.Fatal("invalid DB accepted")
	}
	e := Event{SourceIP: "127.0.0.1"}
	g.Enrich(&e)
	if e.Country != "private" {
		t.Fatal(e)
	}
	if _, err := os.Stat(filepath.Join(g.dir, "city.mmdb")); !os.IsNotExist(err) {
		t.Fatal("invalid DB was saved")
	}
}

func TestGeoOfficialFixtures(t *testing.T) {
	dir := os.Getenv("AUDIT_GEO_TEST_DIR")
	if dir == "" {
		t.Skip("set AUDIT_GEO_TEST_DIR to official MaxMind test fixtures")
	}
	g := NewGeo(t.TempDir())
	for _, kind := range []string{"city", "asn"} {
		b, e := os.ReadFile(filepath.Join(dir, kind+"-test.mmdb"))
		if e != nil {
			t.Fatal(e)
		}
		if e = g.Install(kind, b); e != nil {
			t.Fatal(e)
		}
	}
	e := Event{SourceIP: "81.2.69.142"}
	g.Enrich(&e)
	if e.Country != "GB" || e.City == "" {
		t.Fatalf("fixture result %+v", e)
	}
	if err := g.Install("city", []byte("broken")); err == nil {
		t.Fatal("bad replacement accepted")
	}
	reopen := NewGeo(g.dir)
	r := Event{SourceIP: e.SourceIP}
	reopen.Enrich(&r)
	if r.Country != e.Country {
		t.Fatal("active database lost after failed replacement")
	}
}
