package audit

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/oschwald/maxminddb-golang/v2"
)

type Geo struct {
	once    sync.Once
	mu      sync.RWMutex
	dir     string
	readers map[string]*maxminddb.Reader
	errors  map[string]string
}

func NewGeo(dir string) *Geo {
	return &Geo{dir: dir, readers: map[string]*maxminddb.Reader{}, errors: map[string]string{}}
}

func (g *Geo) load() {
	for _, kind := range []string{"city", "asn"} {
		b, e := os.ReadFile(filepath.Join(g.dir, kind+".mmdb"))
		if e == nil {
			r, e := validateGeo(kind, b)
			if e == nil {
				g.readers[kind] = r
			} else {
				g.errors[kind] = e.Error()
			}
		} else if !os.IsNotExist(e) {
			g.errors[kind] = e.Error()
		}
	}
}

func validateGeo(kind string, b []byte) (*maxminddb.Reader, error) {
	if len(b) > 128<<20 {
		return nil, errors.New("position database exceeds 128 MiB")
	}
	r, e := maxminddb.OpenBytes(b)
	if e != nil {
		return nil, e
	}
	typ := r.Metadata.DatabaseType
	if kind == "city" && !strings.Contains(typ, "City") && !strings.Contains(typ, "Country") || kind == "asn" && !strings.Contains(typ, "ASN") {
		r.Close()
		return nil, errors.New("wrong position database type")
	}
	return r, nil
}

func (g *Geo) Install(kind string, b []byte) error {
	g.once.Do(g.load)
	if kind != "city" && kind != "asn" {
		return errors.New("invalid position database kind")
	}
	r, e := validateGeo(kind, b)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(g.dir, 0o700); e != nil {
		r.Close()
		return e
	}
	f, e := os.CreateTemp(g.dir, ".geo-*")
	if e != nil {
		r.Close()
		return e
	}
	name := f.Name()
	defer os.Remove(name)
	if e = f.Chmod(0o600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		r.Close()
		return e
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	// OpenBytes keeps no file handles, so the active reader remains usable while
	// replacing the file (including on Windows).
	if e = os.Rename(name, filepath.Join(g.dir, kind+".mmdb")); e != nil {
		r.Close()
		return e
	}
	old := g.readers[kind]
	g.readers[kind] = r
	delete(g.errors, kind)
	if old != nil {
		old.Close()
	}
	return nil
}

func (g *Geo) Status() map[string]string {
	g.once.Do(g.load)
	g.mu.RLock()
	defer g.mu.RUnlock()
	s := map[string]string{}
	for k, r := range g.readers {
		s[k] = fmt.Sprintf("%s/%d", r.Metadata.DatabaseType, r.Metadata.BuildEpoch)
	}
	for k, e := range g.errors {
		s[k+"Error"] = e
	}
	return s
}

func (g *Geo) Enrich(e *Event) {
	ip, err := netip.ParseAddr(e.SourceIP)
	if err != nil {
		return
	}
	ip = ip.Unmap()
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		e.Country = "private"
		return
	}
	g.once.Do(g.load)
	g.mu.RLock()
	defer g.mu.RUnlock()
	if r := g.readers["city"]; r != nil {
		var v struct {
			Country struct {
				ISO string `maxminddb:"iso_code"`
			} `maxminddb:"country"`
			City struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"city"`
			Regions []struct {
				Names map[string]string `maxminddb:"names"`
			} `maxminddb:"subdivisions"`
		}
		if r.Lookup(ip).Decode(&v) == nil {
			e.Country = v.Country.ISO
			e.City = geoName(v.City.Names)
			if len(v.Regions) > 0 {
				e.Region = geoName(v.Regions[0].Names)
			}
			e.GeoVersion = fmt.Sprintf("%s/%d", r.Metadata.DatabaseType, r.Metadata.BuildEpoch)
		}
	}
	if r := g.readers["asn"]; r != nil {
		var v struct {
			ASN          uint   `maxminddb:"autonomous_system_number"`
			Organization string `maxminddb:"autonomous_system_organization"`
		}
		if r.Lookup(ip).Decode(&v) == nil {
			e.ASN = v.ASN
			e.Organization = bounded(v.Organization, 256)
		}
	}
}

func geoName(m map[string]string) string {
	if s := m["zh-CN"]; s != "" {
		return bounded(s, 128)
	}
	return bounded(m["en"], 128)
}
