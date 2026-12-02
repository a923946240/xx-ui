package controller

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/a923946240/xx-ui/v3/internal/audit"
	"github.com/a923946240/xx-ui/v3/internal/database"
	"github.com/a923946240/xx-ui/v3/internal/web/middleware"
	"github.com/a923946240/xx-ui/v3/internal/web/session"
)

func TestAuditRejectsAPITokens(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, scope := range []string{"admin", "monitor", "node-sync", "node-admin"} {
		e := gin.New()
		g := e.Group("/audit")
		g.Use(func(c *gin.Context) { c.Set("api_authed", true); c.Set("api_token_scope", scope) })
		NewAuditController(g)
		w := httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/audit/status", nil))
		if w.Code != http.StatusForbidden {
			t.Fatalf("scope %s: %d", scope, w.Code)
		}
		w = httptest.NewRecorder()
		e.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/audit/log", strings.NewReader(`{"confirm":true,"templateRevision":"fake"}`)))
		if w.Code != http.StatusForbidden {
			t.Fatalf("token scope %s configured logs: %d", scope, w.Code)
		}
	}
}

func TestAuditSessionCSRFAndExport(t *testing.T) {
	e, a := newAPIAuthTestEngine(t)
	g := e.Group("/panel/api/audit", a.checkAPIAuth, a.enforceTokenScope, middleware.CSRFMiddleware(getRemoteIp))
	NewAuditController(g)
	e.GET("/test-csrf", func(c *gin.Context) {
		v, err := session.EnsureCSRFToken(c)
		if err != nil {
			c.Status(500)
			return
		}
		c.String(200, v)
	})
	server := httptest.NewServer(e)
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	r, err := client.Get(server.URL + "/panel/api/audit/events")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("anonymous %d", r.StatusCode)
	}
	r, err = client.Get(server.URL + "/test-login")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	body := `{"enabled":true,"eventDays":7,"maxEvents":200000,"usageDays":30}`
	post := func(token string) *http.Response {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/panel/api/audit/config", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", token)
		r, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	r = post("")
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("missing CSRF accepted: %d", r.StatusCode)
	}
	r, err = client.Get(server.URL + "/test-csrf")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(r.Body)
	r.Body.Close()
	r = post(string(raw))
	r.Body.Close()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("session config failed %d", r.StatusCode)
	}
	for _, c := range []struct {
		token, body string
		want        int
	}{
		{"", `{"confirm":true,"templateRevision":"stale"}`, http.StatusForbidden},
		{string(raw), `{"confirm":false,"templateRevision":"stale"}`, http.StatusBadRequest},
		{string(raw), `{"confirm":true,"templateRevision":"stale"}`, http.StatusBadRequest},
	} {
		req, _ := http.NewRequest(http.MethodPost, server.URL+"/panel/api/audit/log", strings.NewReader(c.body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", c.token)
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != c.want {
			t.Fatalf("log setup status %d want %d", response.StatusCode, c.want)
		}
	}
	database.GetDB().Create(&audit.Event{Email: "=unsafe", TargetHost: "example.com", SourceIP: "192.0.2.1"})
	r, err = client.Get(server.URL + "/panel/api/audit/events?limit=500000")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatal("unbounded page accepted")
	}
	r, err = client.Get(server.URL + "/panel/api/audit/export")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = io.ReadAll(r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || !strings.Contains(string(raw), "'=unsafe") {
		t.Fatalf("unsafe or missing CSV: %d", r.StatusCode)
	}
	cfg, _ := audit.GetConfig(database.GetDB())
	if !cfg.Enabled {
		t.Fatal("config not saved")
	}
	r, err = client.Get(server.URL + "/panel/api/audit/status")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	var view map[string]any
	if json.NewDecoder(r.Body).Decode(&view) != nil || view["success"] != true {
		t.Fatal("missing status")
	}
}
