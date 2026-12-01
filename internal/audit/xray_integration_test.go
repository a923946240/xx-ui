package audit

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/proxy"

	"github.com/a923946240/xx-ui/v3/internal/xray"
)

func auditFreePort(t *testing.T) int {
	t.Helper()
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func TestAuditRealXrayTCPUDP(t *testing.T) {
	bin := os.Getenv("XRAY_E2E_BINARY")
	if bin == "" {
		t.Skip("set XRAY_E2E_BINARY to run real Xray SS TCP/UDP integration")
	}
	d := testDB(t)
	cfg := DefaultConfig()
	cfg.Enabled = true
	d.Save(&cfg)
	dir := t.TempDir()
	log := filepath.Join(dir, "access.log")
	os.WriteFile(log, nil, 0o600)
	collector := NewCollector(d)
	if e := collector.Poll(log); e != nil {
		t.Fatal(e)
	}
	ss, socks, apiPort := auditFreePort(t), auditFreePort(t), auditFreePort(t)
	config := map[string]any{
		"log":    map[string]any{"access": log, "loglevel": "info"},
		"api":    map[string]any{"tag": "api", "services": []string{"StatsService"}},
		"dns":    map[string]any{"hosts": map[string]string{"audit-target.test": "127.0.0.1"}},
		"stats":  map[string]any{},
		"policy": map[string]any{"levels": map[string]any{"0": map[string]bool{"statsUserUplink": true, "statsUserDownlink": true, "statsUserOnline": true}}, "system": map[string]bool{"statsInboundUplink": true, "statsInboundDownlink": true}},
		"inbounds": []any{
			map[string]any{"listen": "127.0.0.1", "port": ss, "protocol": "shadowsocks", "tag": "audit-ss", "settings": map[string]any{"method": "aes-256-gcm", "password": "isolated-audit-test-only", "email": "audit-test", "network": "tcp,udp"}},
			map[string]any{"listen": "127.0.0.1", "port": socks, "protocol": "socks", "tag": "audit-client", "settings": map[string]any{"auth": "noauth", "udp": true}},
			map[string]any{"listen": "127.0.0.1", "port": apiPort, "protocol": "tunnel", "tag": "api", "settings": map[string]any{"rewriteAddress": "127.0.0.1"}},
		},
		"outbounds": []any{
			map[string]any{"protocol": "freedom", "tag": "audit-direct", "settings": map[string]any{"domainStrategy": "UseIPv4", "finalRules": []any{map[string]any{"action": "allow", "ip": []string{"127.0.0.0/8"}}}}},
			map[string]any{"protocol": "shadowsocks", "tag": "audit-ss-client", "sendThrough": "127.0.0.2", "settings": map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1", "port": ss, "method": "aes-256-gcm", "password": "isolated-audit-test-only"}}}},
		},
		"routing": map[string]any{"rules": []any{map[string]any{"type": "field", "inboundTag": []string{"api"}, "outboundTag": "api"}, map[string]any{"type": "field", "inboundTag": []string{"audit-client"}, "outboundTag": "audit-ss-client"}}},
	}
	b, _ := json.Marshal(config)
	file := filepath.Join(dir, "config.json")
	os.WriteFile(file, b, 0o600)
	var coreOutput bytes.Buffer
	cmd := exec.Command(bin, "run", "-c", file)
	cmd.Stdout = &coreOutput
	cmd.Stderr = &coreOutput
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	ready := false
	for i := 0; i < 100; i++ {
		c, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", socks), 50*time.Millisecond)
		if e == nil {
			c.Close()
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("isolated core did not start")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, strings.Repeat("audit", 1024)) }))
	defer server.Close()
	dialer, e := proxy.SOCKS5("tcp", fmt.Sprintf("127.0.0.1:%d", socks), nil, proxy.Direct)
	if e != nil {
		t.Fatal(e)
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) { return dialer.Dial(network, addr) }}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 5 * time.Second}
	target := strings.Replace(server.URL, "127.0.0.1", "audit-target.test", 1)
	response, e := client.Get(target)
	if e != nil {
		cmd.Process.Kill()
		cmd.Wait()
		t.Log(coreOutput.String())
		t.Fatal(e)
	}
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	if e != nil || len(body) != 5120 {
		t.Fatalf("TCP response %d %v", len(body), e)
	}
	// SOCKS UDP associate -> encrypted SS UDP -> local echo, no Internet dependency.
	udp, e := net.ListenPacket("udp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer udp.Close()
	go func() {
		b := make([]byte, 2048)
		n, addr, err := udp.ReadFrom(b)
		if err == nil {
			udp.WriteTo(b[:n], addr)
		}
	}()
	control, e := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", socks), time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer control.Close()
	control.SetDeadline(time.Now().Add(5 * time.Second))
	control.Write([]byte{5, 1, 0})
	hello := make([]byte, 2)
	if _, e = io.ReadFull(control, hello); e != nil || hello[1] != 0 {
		t.Fatal("SOCKS greeting failed")
	}
	control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0})
	reply := make([]byte, 10)
	if _, e = io.ReadFull(control, reply); e != nil || reply[1] != 0 || reply[3] != 1 {
		t.Fatal("UDP associate failed")
	}
	dest := udp.LocalAddr().(*net.UDPAddr)
	packet := []byte{0, 0, 0, 1, 127, 0, 0, 1, byte(dest.Port >> 8), byte(dest.Port)}
	payload := []byte("audit-udp-roundtrip")
	packet = append(packet, payload...)
	socket, e := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(binary.BigEndian.Uint16(reply[8:]))})
	if e != nil {
		t.Fatal(e)
	}
	defer socket.Close()
	socket.SetDeadline(time.Now().Add(5 * time.Second))
	socket.Write(packet)
	recv := make([]byte, 2048)
	n, e := socket.Read(recv)
	if e != nil || !bytes.HasSuffix(recv[:n], payload) {
		t.Fatalf("UDP roundtrip failed %v", e)
	}
	api := xray.XrayAPI{}
	if e = api.Init(apiPort); e != nil {
		t.Fatal(e)
	}
	defer api.Close()
	// QueryStats does not reset counters; record one verified account snapshot as
	// a delta in this isolated one-shot test. Production uses existing accounting.
	_, _, e = api.GetTraffic()
	if e != nil {
		t.Fatal(e)
	}
	response, e = client.Get(target)
	if e != nil {
		t.Fatal(e)
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	var moved bool
	for i := 0; i < 20; i++ {
		_, cs, err := api.GetTraffic()
		if err != nil {
			t.Fatal(err)
		}
		for _, ct := range cs {
			if ct.Email == "audit-test" && ct.Up > 0 && ct.Down > 0 {
				moved = true
				if e = RecordUsage(d, "test:1", ct.Email, ct.Up, ct.Down, time.Now().UnixMilli()); e != nil {
					t.Fatal(e)
				}
			}
		}
		if moved {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !moved {
		t.Fatal("real account counters did not move")
	}
	// Keep a known TCP echo session open while sampling online IPs. A finished
	// HTTP request may already have released its underlying dispatch context.
	liveTarget, liveErr := net.Listen("tcp", "127.0.0.1:0")
	if liveErr != nil {
		t.Fatal(liveErr)
	}
	defer liveTarget.Close()
	go func() {
		c, e := liveTarget.Accept()
		if e == nil {
			defer c.Close()
			io.Copy(c, c)
		}
	}()
	liveConn, liveErr := dialer.Dial("tcp", liveTarget.Addr().String())
	if liveErr != nil {
		t.Fatal(liveErr)
	}
	defer liveConn.Close()
	liveConn.SetDeadline(time.Now().Add(5 * time.Second))
	liveConn.Write([]byte("live"))
	liveReply := make([]byte, 4)
	if _, e = io.ReadFull(liveConn, liveReply); e != nil || string(liveReply) != "live" {
		t.Fatal("live echo failed", e)
	}
	onlineUsers, onlineErr := api.GetOnlineUsers()
	if onlineErr != nil {
		t.Fatal(onlineErr)
	}
	live := false
	for _, user := range onlineUsers {
		if user.Email == "audit-test" {
			for _, ip := range user.IPs {
				if ip.IP == "127.0.0.2" {
					live = true
				}
			}
		}
	}
	if !live {
		t.Fatalf("real connected client IP was not observed: %+v", onlineUsers)
	}
	for i := 0; i < 20; i++ {
		if e = collector.Poll(log); e != nil {
			t.Fatal(e)
		}
		var n int64
		d.Model(&Event{}).Where("email = ?", "audit-test").Count(&n)
		if n >= 3 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	var events []Event
	d.Where("email = ?", "audit-test").Find(&events)
	tcpOK, udpOK := false, false
	for _, event := range events {
		if event.SourceIP != "127.0.0.2" || event.Inbound != "audit-ss" || event.Outbound != "audit-direct" {
			t.Fatalf("wrong real metadata %+v", event)
		}
		if event.Network == "tcp" && event.TargetHost == "audit-target.test" {
			tcpOK = true
		}
		if event.Network == "udp" && event.TargetPort == strconv.Itoa(dest.Port) {
			udpOK = true
		}
	}
	if !tcpOK || !udpOK {
		t.Fatalf("real TCP/UDP coverage: tcp=%v udp=%v records=%+v", tcpOK, udpOK, events)
	}
	before := len(events)
	again := NewCollector(d)
	again.Poll(log)
	var after int64
	d.Model(&Event{}).Where("email = ?", "audit-test").Count(&after)
	if int(after) != before {
		t.Fatal("restart duplicated history")
	}
	t.Logf("real SS TCP + UDP; live client IP; %d account access records; counters and restart persistence verified", len(events))
}
