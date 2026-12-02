package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	statsService "github.com/xtls/xray-core/app/stats/command"
	"google.golang.org/grpc"

	"github.com/a923946240/xx-ui/v3/internal/config"
	"github.com/a923946240/xx-ui/v3/internal/util/json_util"
	"github.com/a923946240/xx-ui/v3/internal/xray"
)

type AuditLogSetup struct {
	Path        string `json:"path"`
	Backup      string `json:"backup"`
	Applied     bool   `json:"applied"`
	revision    string
	runtimePath string
}

// The caller must be an interactive administrator and explicitly confirm.
// No credentials or routing sections are decoded into generic floating values.
func saveAuditAccessLog(expected string) (*AuditLogSetup, error) {
	if expected == "" {
		return nil, errors.New("a fresh Xray template revision is required")
	}
	externalConfigMu.Lock()
	defer externalConfigMu.Unlock()
	s := &XraySettingService{}
	current, err := s.GetXrayConfigTemplate()
	if err != nil {
		return nil, err
	}
	if XrayTemplateETag(current) != expected {
		return nil, ErrXrayTemplateChanged
	}
	var root map[string]json.RawMessage
	if err = json.Unmarshal([]byte(UnwrapXrayTemplateConfig(current)), &root); err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("invalid Xray template")
	}
	var source struct {
		Log json.RawMessage `json:"log"`
	}
	if err = json.Unmarshal([]byte(UnwrapXrayTemplateConfig(current)), &source); err != nil {
		return nil, err
	}
	log := map[string]json.RawMessage{}
	if raw := source.Log; len(raw) > 0 && string(raw) != "null" {
		if err = json.Unmarshal(raw, &log); err != nil {
			return nil, err
		}
	}
	var sourceLog struct {
		Access string `json:"access"`
		Level  string `json:"loglevel"`
	}
	if len(source.Log) > 0 && string(source.Log) != "null" {
		if err = json.Unmarshal(source.Log, &sourceLog); err != nil {
			return nil, err
		}
	}
	path := sourceLog.Access
	for key := range root {
		if strings.EqualFold(key, "log") {
			delete(root, key)
		}
	}
	for key := range log {
		if strings.EqualFold(key, "access") || strings.EqualFold(key, "maskAddress") {
			delete(log, key)
		}
		if strings.EqualFold(sourceLog.Level, "none") && (strings.EqualFold(key, "loglevel") || strings.EqualFold(key, "error")) {
			delete(log, key)
		}
	}
	if strings.EqualFold(sourceLog.Level, "none") {
		log["loglevel"] = json.RawMessage(`"warning"`)
		log["error"] = json.RawMessage(`"none"`)
	}
	if path == "" || path == "none" {
		path, err = filepath.Abs(filepath.Join(config.GetLogFolder(), "access.log"))
		if err != nil {
			return nil, err
		}
	}
	log["access"], err = json.Marshal(path)
	if err != nil {
		return nil, err
	}
	delete(log, "maskAddress")
	root["log"], err = json.Marshal(log)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(root)
	if err != nil {
		return nil, err
	}
	// Validate using the existing template validator, without rewriting routes.
	if err = s.CheckXrayConfig(string(raw)); err != nil {
		return nil, err
	}
	backupDir := filepath.Join(config.GetDBFolderPath(), "audit-template-backups")
	if err = os.MkdirAll(backupDir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(backupDir, "xray-template-*.json")
	if err != nil {
		return nil, err
	}
	backup := f.Name()
	if err = restrictAuditFile(f); err != nil {
		_ = f.Close()
		_ = os.Remove(backup)
		return nil, err
	}
	_, writeErr := f.WriteString(current)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(backup)
		return nil, writeErr
	}
	if closeErr != nil {
		_ = os.Remove(backup)
		return nil, closeErr
	}
	var target struct {
		Access string `json:"access"`
	}
	if err = json.Unmarshal(resolveXrayLogPaths(json_util.RawMessage(root["log"])), &target); err != nil {
		return nil, err
	}
	actual, err := filepath.Abs(target.Access)
	if err != nil {
		return nil, err
	}
	if err = secureAuditLogFile(actual); err != nil {
		return nil, fmt.Errorf("backup saved at %s; access log permissions could not be secured: %w", backup, err)
	}
	if err = s.saveSetting("xrayTemplateConfig", string(raw)); err != nil {
		return nil, fmt.Errorf("backup saved at %s; template save failed: %w", backup, err)
	}
	return &AuditLogSetup{Path: path, Backup: backup, revision: XrayTemplateETag(string(raw)), runtimePath: actual}, nil
}

func secureAuditLogFile(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err == nil && !info.Mode().IsRegular() {
		return errors.New("access log must be a regular file, not a symlink or device")
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	flags := os.O_APPEND | os.O_WRONLY
	if os.IsNotExist(err) {
		flags |= os.O_CREATE | os.O_EXCL
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || info != nil && !os.SameFile(info, opened) {
		return errors.New("access log file changed while securing permissions")
	}
	return restrictAuditFile(f)
}

func ConfigureAuditAccessLog(expected string) (*AuditLogSetup, error) {
	wasRunning := (&XrayService{}).IsXrayRunning()
	result, err := saveAuditAccessLog(expected)
	if err != nil {
		return nil, err
	}
	if !wasRunning {
		return result, nil
	}
	if err = (&XrayService{}).RestartXray(false); err != nil {
		return result, fmt.Errorf("access log template saved; applying failed; backup at %s: %w", result.Backup, err)
	}
	if err = waitForAuditLog(result, 5*time.Second); err != nil {
		return result, fmt.Errorf("access log template saved; application could not be verified; backup at %s: %w", result.Backup, err)
	}
	result.Applied = true
	collector, _ := AuditRuntime()
	_ = collector.PollSource(xray.GetAccessLogPath)
	return result, nil
}

func waitForAuditLog(result *AuditLogSetup, timeout time.Duration) error {
	p := currentXrayProcess()
	if p == nil {
		return ErrXrayNotRunning
	}
	if p.GetAPIPort() <= 0 {
		return errors.New("Xray API is unavailable; saved log settings require manual verification")
	}
	var api xray.XrayAPI
	if err := api.Init(p.GetAPIPort()); err != nil {
		return err
	}
	defer api.Close()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		current, err := (&SettingService{}).GetXrayConfigTemplate()
		if err != nil {
			return err
		}
		if XrayTemplateETag(current) != result.revision {
			return ErrXrayTemplateChanged
		}
		if currentXrayProcess() != p || !p.IsRunning() {
			return ErrXrayNotRunning
		}
		var log struct {
			Access string `json:"access"`
			Mask   string `json:"maskAddress"`
			Level  string `json:"loglevel"`
		}
		cfg := p.GetConfig()
		if cfg == nil {
			return errors.New("running Xray configuration unavailable")
		}
		if err = json.Unmarshal(cfg.LogConfig, &log); err != nil {
			return err
		}
		actual, err := filepath.Abs(log.Access)
		if err != nil {
			return err
		}
		if actual != result.runtimePath || log.Mask != "" || strings.EqualFold(log.Level, "none") {
			return errors.New("running log settings do not match the saved template")
		}
		rpcDeadline := time.Now().Add(500 * time.Millisecond)
		if deadline.Before(rpcDeadline) {
			rpcDeadline = deadline
		}
		ctx, cancel := context.WithDeadline(context.Background(), rpcDeadline)
		_, err = (*api.StatsServiceClient).GetSysStats(ctx, &statsService.SysStatsRequest{}, grpc.WaitForReady(true))
		cancel()
		if err == nil {
			current, err = (&SettingService{}).GetXrayConfigTemplate()
			if err != nil {
				return err
			}
			if XrayTemplateETag(current) != result.revision {
				return ErrXrayTemplateChanged
			}
			if currentXrayProcess() != p || !p.IsRunning() {
				return ErrXrayNotRunning
			}
			return nil
		}
		if remaining := time.Until(deadline); remaining > 0 {
			time.Sleep(min(50*time.Millisecond, remaining))
		}
	}
	return errors.New("Xray readiness check timed out")
}
