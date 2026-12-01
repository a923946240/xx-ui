package audit

import (
	"encoding/csv"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ParseAccess accepts only access records, never error-log lines. No raw line
// is retained because it may contain attacker-controlled or private content.
func ParseAccess(line string) (Event, bool) {
	var e Event
	if len(line) > 16384 {
		return e, false
	}
	f := strings.Fields(line)
	if len(f) < 6 {
		return e, false
	}
	ts, err := time.ParseInLocation("2006/01/02 15:04:05.999999999", f[0]+" "+f[1], time.Local)
	if err != nil {
		return e, false
	}
	e.Time = ts.UnixMilli()
	// AccessMessage.String writes a fixed header. Never scan account names or
	// rejection reasons for connection field tokens.
	if f[2] != "from" || (f[4] != "accepted" && f[4] != "rejected") {
		return Event{}, false
	}
	e.SourceIP, e.SourcePort = address(f[3])
	e.Outcome = f[4]
	target := f[5]
	if network, rest, ok := strings.Cut(target, ":"); ok && (network == "tcp" || network == "udp") {
		e.Network = network
		target = rest
	}
	e.TargetHost, e.TargetPort = address(target)
	if e.SourceIP == "" {
		return Event{}, false
	}
	suffix := line
	// A route bracket is distinct from an IPv6 source and may contain spaces.
	if m := routePattern.FindStringSubmatchIndex(line); len(m) == 6 {
		e.Inbound = bounded(line[m[2]:m[3]], 256)
		e.Outbound = bounded(line[m[4]:m[5]], 256)
		suffix = line[m[1]:]
	}
	const marker = " email: "
	// An embedded second marker is ambiguous in this unescaped text format;
	// retain the access record without guessing which account owns it.
	if strings.Count(suffix, marker) == 1 {
		_, name, _ := strings.Cut(suffix, marker)
		e.Email = bounded(strings.TrimRight(name, "\r\n"), 320)
	}
	e.SourceIP = bounded(e.SourceIP, 128)
	e.TargetHost = bounded(e.TargetHost, 1024)
	return e, true
}

var routePattern = regexp.MustCompile(`\s\[([^\[\]]*)\s(?:->|>>)\s([^\[\]]*)\]`)

func address(s string) (string, string) {
	s = strings.TrimPrefix(s, "/")
	if a, b, ok := strings.Cut(s, ":"); ok && (a == "tcp" || a == "udp") {
		s = b
	}
	h, p, err := net.SplitHostPort(s)
	if err == nil {
		if _, err = strconv.ParseUint(p, 10, 16); err == nil {
			return h, p
		}
	}
	return s, ""
}

func bounded(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func CSVCell(s string) string {
	v := strings.TrimLeft(s, " \t\r\n")
	if v != "" && strings.ContainsRune("=+-@", rune(v[0])) {
		return "'" + s
	}
	return s
}

var csvHeader = []string{"time", "client", "source_ip", "source_port", "country", "region", "city", "asn", "organization", "network", "target", "port", "inbound", "outbound", "outcome"}

func eventCSVRow(e Event) []string {
	row := []string{time.UnixMilli(e.Time).UTC().Format(time.RFC3339Nano), e.Email, e.SourceIP, e.SourcePort, e.Country, e.Region, e.City, strconv.FormatUint(uint64(e.ASN), 10), e.Organization, e.Network, e.TargetHost, e.TargetPort, e.Inbound, e.Outbound, e.Outcome}
	for i := range row {
		row[i] = CSVCell(row[i])
	}
	return row
}

func ExportCSV(w io.Writer, events []Event) error {
	c := csv.NewWriter(w)
	if err := c.Write(csvHeader); err != nil {
		return err
	}
	for _, e := range events {
		if err := c.Write(eventCSVRow(e)); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}
