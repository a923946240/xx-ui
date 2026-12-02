package controller

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/a923946240/xx-ui/v3/internal/audit"
	"github.com/a923946240/xx-ui/v3/internal/database"
	"github.com/a923946240/xx-ui/v3/internal/database/model"
	"github.com/a923946240/xx-ui/v3/internal/web/service"
	"github.com/a923946240/xx-ui/v3/internal/web/session"
)

// Audit intentionally accepts only interactive administrator sessions. Node,
// monitor and even admin API tokens cannot export browsing metadata.
func auditSessionOnly(c *gin.Context) {
	if c.GetBool("api_authed") {
		c.AbortWithStatus(http.StatusForbidden)
		return
	}
	if !session.IsLogin(c) {
		c.AbortWithStatus(http.StatusUnauthorized)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func NewAuditController(g *gin.RouterGroup) {
	g.Use(auditSessionOnly)
	g.GET("/status", func(c *gin.Context) { v, e := service.AuditStatus(); auditReply(c, v, e) })
	g.POST("/log", func(c *gin.Context) {
		var body struct {
			Confirm          bool   `json:"confirm"`
			TemplateRevision string `json:"templateRevision"`
		}
		if c.ShouldBindJSON(&body) != nil || !body.Confirm || body.TemplateRevision == "" {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		result, err := service.ConfigureAuditAccessLog(body.TemplateRevision)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": err.Error(), "obj": result})
			return
		}
		auditReply(c, result, nil)
	})
	g.GET("/events", func(c *gin.Context) {
		f, ok := auditFilter(c)
		if !ok {
			return
		}
		v, e := audit.QueryEvents(database.GetDB(), f)
		auditReply(c, v, e)
	})
	g.GET("/accounts", func(c *gin.Context) {
		f, ok := auditFilter(c)
		if !ok {
			return
		}
		v, e := audit.QueryAccounts(database.GetDB(), f)
		auditReply(c, v, e)
	})
	g.GET("/usage", func(c *gin.Context) {
		f, ok := auditFilter(c)
		if !ok {
			return
		}
		if f.Until == 0 {
			f.Until = time.Now().UnixMilli()
		}
		if f.Since == 0 {
			f.Since = f.Until - 86400000
		}
		v, e := audit.QueryUsage(database.GetDB(), f.Since, f.Until, f.ClientKey)
		auditReply(c, v, e)
	})
	g.GET("/online", func(c *gin.Context) {
		users, supported, e := (&service.XrayService{}).GetOnlineUsers()
		if e != nil {
			auditReply(c, nil, e)
			return
		}
		_, geo := service.AuditRuntime()
		result := make([]gin.H, 0, len(users))
		keys := map[string]string{}
		for start := 0; start < len(users); start += 500 {
			names := []string{}
			for _, u := range users[start:min(start+500, len(users))] {
				names = append(names, u.Email)
			}
			var owners []model.ClientRecord
			if err := database.GetDB().Select("id,email").Where("email IN ?", names).Find(&owners).Error; err != nil {
				auditReply(c, nil, err)
				return
			}
			for _, o := range owners {
				keys[o.Email] = fmt.Sprintf("client:%d", o.Id)
			}
		}
		for _, u := range users {
			ips := make([]gin.H, 0, len(u.IPs))
			for _, ip := range u.IPs {
				event := audit.Event{SourceIP: ip.IP}
				geo.Enrich(&event)
				ips = append(ips, gin.H{"ip": ip.IP, "lastSeen": ip.LastSeen, "country": event.Country, "region": event.Region, "city": event.City, "asn": event.ASN, "organization": event.Organization})
			}
			result = append(result, gin.H{"email": u.Email, "clientKey": keys[u.Email], "ips": ips})
		}
		auditReply(c, gin.H{"users": result, "supported": supported, "observedAt": time.Now().UnixMilli()}, nil)
	})
	g.GET("/export", func(c *gin.Context) {
		f, ok := auditFilter(c)
		if !ok {
			return
		}
		count, e := audit.CSVExportCount(database.GetDB(), f)
		if e != nil {
			auditReply(c, nil, e)
			return
		}
		// Stream database rows to a private spool before sending headers, so a DB
		// failure produces an explicit error instead of a successful partial CSV.
		file, e := os.CreateTemp("", "xxui-audit-export-*.csv")
		if e != nil {
			auditReply(c, nil, e)
			return
		}
		defer os.Remove(file.Name())
		defer file.Close()
		if e = audit.StreamCSV(database.GetDB(), f, file); e != nil {
			auditReply(c, nil, e)
			return
		}
		if _, e = file.Seek(0, io.SeekStart); e != nil {
			auditReply(c, nil, e)
			return
		}
		c.Header("Content-Disposition", "attachment; filename=connection-audit.csv")
		c.Header("X-Audit-Truncated", strconv.FormatBool(count > 50000))
		c.Header("Content-Type", "text/csv; charset=utf-8")
		http.ServeContent(c.Writer, c.Request, "connection-audit.csv", time.Time{}, file)
	})
	g.POST("/config", func(c *gin.Context) {
		var body struct {
			audit.Config
			Confirm bool `json:"confirm"`
		}
		if e := c.ShouldBindJSON(&body); e != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		e := audit.SaveConfig(database.GetDB(), body.Config, body.Confirm)
		auditReply(c, nil, e)
	})
	g.POST("/prune", func(c *gin.Context) {
		var body struct {
			Confirm bool `json:"confirm"`
		}
		if c.ShouldBindJSON(&body) != nil || !body.Confirm {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		cfg, e := audit.GetConfig(database.GetDB())
		if e == nil {
			e = audit.Prune(database.GetDB(), cfg, time.Now())
		}
		auditReply(c, nil, e)
	})
	g.POST("/geo/:kind", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 129<<20)
		if e := c.Request.ParseMultipartForm(1 << 20); e != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		if c.Request.MultipartForm != nil {
			defer func() { _ = c.Request.MultipartForm.RemoveAll() }()
		}
		f, _, e := c.Request.FormFile("file")
		if e != nil {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, (128<<20)+1))
		if e != nil {
			auditReply(c, nil, e)
			return
		}
		_, g := service.AuditRuntime()
		e = g.Install(c.Param("kind"), b)
		auditReply(c, nil, e)
	})
}

func auditReply(c *gin.Context, v any, e error) {
	if e != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "msg": e.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "obj": v})
}

func auditFilter(c *gin.Context) (audit.Filter, bool) {
	var f audit.Filter
	if e := c.ShouldBindQuery(&f); e != nil {
		c.AbortWithStatus(http.StatusBadRequest)
		return f, false
	}
	if e := f.Validate(); e != nil {
		auditReply(c, nil, e)
		return f, false
	}
	return f, true
}
