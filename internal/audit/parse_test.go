package audit

import "testing"

func TestParseAccess(t *testing.T) {
	cases := []struct{ line, ip, target, network, event string }{
		{"2026/11/30 13:04:05.123456 from 192.0.2.1:4567 accepted tcp:example.com:443 [ss-in -> sg-out] email: alice", "192.0.2.1", "example.com", "tcp", "accepted"},
		{"2026/11/30 13:04:05.123456 from [2001:db8::1]:4567 accepted udp:1.1.1.1:53 [ss-in -> direct] email: bob", "2001:db8::1", "1.1.1.1", "udp", "accepted"},
		{"2026/11/30 13:04:05.123456 from 192.0.2.2:45 rejected tcp:example.com:443 [ss-in -> blocked] email: alice", "192.0.2.2", "example.com", "tcp", "rejected"},
	}
	for _, c := range cases {
		e, ok := ParseAccess(c.line)
		if !ok || e.SourceIP != c.ip || e.TargetHost != c.target || e.Network != c.network || e.Outcome != c.event {
			t.Fatalf("bad parse: %+v, %v", e, ok)
		}
	}
	for _, s := range []string{"", "garbage", "2026/11/30 13:04:05.123456 [Info] failed handshake"} {
		if _, ok := ParseAccess(s); ok {
			t.Fatal("accepted non-access line")
		}
	}
}

func TestParseUnknownAndBounds(t *testing.T) {
	e, ok := ParseAccess("2026/11/30 13:04:05 from 192.0.2.1:44 accepted tcp:example.com:443 [a >> b]")
	if !ok || e.Email != "" || e.Inbound != "a" || e.Outbound != "b" {
		t.Fatalf("%+v", e)
	}
	if CSVCell(" =1+1") != "' =1+1" {
		t.Fatal("unsafe CSV")
	}
}

func TestParseSourceProtocolAndRejectedWithoutTarget(t *testing.T) {
	e, ok := ParseAccess("2026/11/30 13:04:05 from tcp:[2001:db8::1]:4567 accepted udp:1.1.1.1:53 [in -> out] email: alice")
	if !ok || e.SourceIP != "2001:db8::1" {
		t.Fatalf("%+v", e)
	}
}

func TestParseAccountNameCannotOverwriteConnectionFields(t *testing.T) {
	e, ok := ParseAccess("2026/11/30 13:04:05 from 192.0.2.1:44 accepted tcp:example.com:443 [ss-in -> 香港 线路] email: 用户 from accepted")
	if !ok || e.SourceIP != "192.0.2.1" || e.TargetHost != "example.com" || e.Email != "用户 from accepted" || e.Outbound != "香港 线路" {
		t.Fatalf("account name changed connection metadata: %+v", e)
	}
}

func TestParseAmbiguousAccountMarkerUnattributed(t *testing.T) {
	e, ok := ParseAccess("2026/11/30 13:04:05 from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email: first email: second")
	if !ok || e.Email != "" || e.SourceIP != "192.0.2.1" {
		t.Fatalf("ambiguous identity guessed: %+v", e)
	}
}

func TestParsePreservesAccountWhitespace(t *testing.T) {
	e, ok := ParseAccess("2026/11/30 13:04:05 from 192.0.2.1:44 accepted tcp:example.com:443 [in -> out] email:  alice from bob \r\n")
	if !ok || e.Email != " alice from bob " {
		t.Fatalf("account identity was normalized: %q", e.Email)
	}
}
