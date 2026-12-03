package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginabi"
	"github.com/router-for-me/CLIProxyAPI/v7/sdk/pluginapi"
	"gopkg.in/yaml.v3"
)

const (
	pluginID           = "codex-5h-quota-warmer"
	pluginName         = "Codex Five-Hour Quota Warmer"
	pluginVersion      = "0.2.0"
	maxLogsDefault     = 200
	maxSchedules       = 48
	maxCredentials     = 1000
	manualRunInterval  = time.Minute
	scheduleClockCheck = 15 * time.Second
)

var globalWarmer = newWarmer()

type pluginConfig struct {
	Enabled       bool       `yaml:"enabled"`
	Model         string     `yaml:"model"`
	Prompt        string     `yaml:"prompt"`
	Timezone      string     `yaml:"timezone"`
	Schedules     []schedule `yaml:"schedules"`
	MaxLogEntries int        `yaml:"max_log_entries"`
	StateFile     string     `yaml:"state_file"`
}

type schedule struct {
	ID      string `yaml:"id" json:"id"`
	At      string `yaml:"at" json:"at"`
	Enabled *bool  `yaml:"enabled" json:"enabled,omitempty"`
}

type scheduledRun struct {
	ID       string    `json:"id"`
	At       string    `json:"at"`
	BaseTime time.Time `json:"base_time"`
	Time     time.Time `json:"time"`
}

type warmResult struct {
	CredentialNumber int `json:"credential_number,omitempty"`
	AuthID     string `json:"auth_id,omitempty"`
	Label      string `json:"label,omitempty"`
	Model      string `json:"model"`
	StatusCode int    `json:"status_code,omitempty"`
	Success    bool   `json:"success"`
	Error      string `json:"error,omitempty"`
}

type logEntry struct {
	Time    time.Time      `json:"time"`
	Level   string         `json:"level"`
	Event   string         `json:"event"`
	Message string         `json:"message"`
	Fields  map[string]any `json:"fields,omitempty"`
}

type warmerStatus struct {
	Plugin        string         `json:"plugin"`
	Version       string         `json:"version"`
	Running       bool           `json:"running"`
	Model         string         `json:"model"`
	Timezone      string         `json:"timezone"`
	Schedules     []scheduledRun `json:"schedules"`
	LastRun       *time.Time     `json:"last_run,omitempty"`
	LastSource    string         `json:"last_source,omitempty"`
	LastResults   []warmResult   `json:"last_results"`
	LogCount      int            `json:"log_count"`
	StateError    string         `json:"state_error,omitempty"`
	Configuration pluginConfig   `json:"configuration"`
}

type authListResponse struct {
	Files []pluginapi.HostAuthFileEntry `json:"files"`
}

type authSelection struct {
	Total       int
	Codex       int
	Disabled    int
	Unavailable int
	Inactive    int
	MissingID   int
}

type lifecycleRequest struct {
	ConfigYAML []byte `json:"config_yaml"`
}

type managementRequest struct {
	Method string          `json:"Method"`
	Path   string          `json:"Path"`
	Body   json.RawMessage `json:"Body"`
}

type managementResponse struct {
	StatusCode int         `json:"StatusCode"`
	Headers    http.Header `json:"Headers"`
	Body       []byte      `json:"Body"`
}

type registration struct {
	SchemaVersion uint32                   `json:"schema_version"`
	Metadata      pluginapi.Metadata       `json:"metadata"`
	Capabilities  registrationCapabilities `json:"capabilities"`
}

type registrationCapabilities struct {
	ManagementAPI bool `json:"management_api"`
}

type managementRegistration struct {
	Routes    []managementRoute    `json:"routes,omitempty"`
	Resources []managementResource `json:"resources,omitempty"`
}

type managementRoute struct {
	Method string `json:"Method"`
	Path   string `json:"Path"`
}

type managementResource struct {
	Path        string `json:"Path"`
	Menu        string `json:"Menu"`
	Description string `json:"Description"`
}

type warmer struct {
	mu          sync.RWMutex
	config      pluginConfig
	stop        chan struct{}
	done        chan struct{}
	planned     scheduledRun
	running     bool
	lastManualStart time.Time
	lastRun     time.Time
	lastSource  string
	lastResults []warmResult
	logs        []logEntry
	stateFile   string
	stateError  string
	stateLocked bool
}

func newWarmer() *warmer {
	return &warmer{config: defaultPluginConfig()}
}

func defaultPluginConfig() pluginConfig {
	return pluginConfig{
		Model:         "gpt-5.6-luna",
		Prompt:        "Reply with exactly: quota window activated",
		Timezone:      "Asia/Singapore",
		MaxLogEntries: maxLogsDefault,
		StateFile:     defaultStateFile(),
	}
}

func parsePluginConfig(raw []byte) (pluginConfig, error) {
	cfg := defaultPluginConfig()
	if len(raw) == 0 {
		return cfg, nil
	}
	if errUnmarshal := yaml.Unmarshal(raw, &cfg); errUnmarshal != nil {
		return pluginConfig{}, fmt.Errorf("invalid plugin configuration YAML")
	}
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Model == "" || len(cfg.Model) > 256 {
		return pluginConfig{}, fmt.Errorf("model must contain 1 to 256 bytes")
	}
	cfg.Prompt = strings.TrimSpace(cfg.Prompt)
	if cfg.Prompt == "" || len(cfg.Prompt) > 4096 {
		return pluginConfig{}, fmt.Errorf("prompt must contain 1 to 4096 bytes")
	}
	cfg.Timezone = strings.TrimSpace(cfg.Timezone)
	if cfg.Timezone == "" {
		cfg.Timezone = "Asia/Singapore"
	}
	if len(cfg.Timezone) > 128 {
		return pluginConfig{}, fmt.Errorf("timezone exceeds length limit")
	}
	if _, errLocation := time.LoadLocation(cfg.Timezone); errLocation != nil {
		return pluginConfig{}, fmt.Errorf("invalid timezone")
	}
	if cfg.MaxLogEntries <= 0 {
		cfg.MaxLogEntries = maxLogsDefault
	}
	if cfg.MaxLogEntries > 2000 {
		return pluginConfig{}, fmt.Errorf("max_log_entries must not exceed 2000")
	}
	cfg.StateFile = strings.TrimSpace(cfg.StateFile)
	if cfg.StateFile == "" {
		cfg.StateFile = defaultStateFile()
	}
	stateFile, errPath := secureStatePath(cfg.StateFile)
	if errPath != nil {
		return pluginConfig{}, errPath
	}
	cfg.StateFile = stateFile
	if len(cfg.Schedules) > maxSchedules {
		return pluginConfig{}, fmt.Errorf("too many schedules (maximum %d)", maxSchedules)
	}
	seen := make(map[string]struct{}, len(cfg.Schedules))
	seenTimes := make(map[string]struct{}, len(cfg.Schedules))
	for index := range cfg.Schedules {
		item := &cfg.Schedules[index]
		item.ID = strings.TrimSpace(item.ID)
		item.At = strings.TrimSpace(item.At)
		if item.ID == "" || len(item.ID) > 64 {
			return pluginConfig{}, fmt.Errorf("schedules[%d].id must contain 1 to 64 bytes", index)
		}
		if item.At == "" {
			return pluginConfig{}, fmt.Errorf("schedules[%d].at is required", index)
		}
		parsed, errParse := time.Parse("15:04", item.At)
		if errParse != nil {
			return pluginConfig{}, fmt.Errorf("schedules[%d].at must use HH:MM", index)
		}
		item.At = parsed.Format("15:04")
		if _, duplicate := seen[item.ID]; duplicate {
			return pluginConfig{}, fmt.Errorf("duplicate schedule ID at index %d", index)
		}
		seen[item.ID] = struct{}{}
		if scheduleEnabled(*item) {
			if _, duplicate := seenTimes[item.At]; duplicate {
				return pluginConfig{}, fmt.Errorf("more than one enabled schedule uses %s", item.At)
			}
			seenTimes[item.At] = struct{}{}
		}
	}
	return cfg, nil
}

func scheduleEnabled(item schedule) bool {
	return item.Enabled == nil || *item.Enabled
}

func (w *warmer) Configure(cfg pluginConfig) {
	w.mu.RLock()
	unchanged := w.stateFile == cfg.StateFile && reflect.DeepEqual(w.config, cfg)
	w.mu.RUnlock()
	if unchanged {
		return
	}
	w.Stop()
	w.mu.Lock()
	pending := w.planned.Time
	if !cfg.Enabled || cfg.Timezone != w.config.Timezone || !reflect.DeepEqual(cfg.Schedules, w.config.Schedules) {
		pending = time.Time{}
	}
	var recoveredFromDisk bool
	w.config = cfg
	if w.stateFile != cfg.StateFile {
		pending = time.Time{}
		state, loaded, errLoad := loadRunState(cfg.StateFile)
		w.stateFile = cfg.StateFile
		w.stateLocked = errLoad != nil
		w.stateError = ""
		if errLoad != nil {
			w.stateError = "Unable to load warm-up history"
		} else if loaded {
			w.lastRun = state.LastRun
			w.lastSource = state.LastSource
			w.lastResults = state.LastResults
			w.logs = state.Logs
			if cfg.Enabled {
				pending = state.NextScheduledAt
				recoveredFromDisk = !pending.IsZero()
			}
			if len(w.logs) > cfg.MaxLogEntries {
				w.logs = append([]logEntry(nil), w.logs[len(w.logs)-cfg.MaxLogEntries:]...)
			}
		}
	}
	w.planned = scheduledRun{Time: pending}
	loadError := w.stateError
	if cfg.Enabled {
		w.stop = make(chan struct{})
		w.done = make(chan struct{})
	}
	stop, done := w.stop, w.done
	w.mu.Unlock()
	if loadError != "" {
		w.logStateFailure(loadError)
	}
	w.recordLog("info", "configuration.updated", "Warm-up configuration updated", map[string]any{
		"schedule_count": len(cfg.Schedules),
		"timezone":       cfg.Timezone,
		"model":          cfg.Model,
	})
	if !cfg.Enabled {
		return
	}
	go w.runScheduleLoop(cfg, pending, recoveredFromDisk, stop, done)
}

func (w *warmer) Stop() {
	w.mu.Lock()
	stop := w.stop
	done := w.done
	w.stop = nil
	w.done = nil
	w.mu.Unlock()
	if stop == nil {
		return
	}
	close(stop)
	if done != nil {
		<-done
	}
}

func (w *warmer) runScheduleLoop(cfg pluginConfig, pending time.Time, recoveredFromDisk bool, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	now := time.Now()
	next, okNext := nextScheduledRun(cfg, now)
	if !okNext {
		return
	}
	if saved, ok := restoreScheduledRun(cfg, pending); ok {
		next = saved
	}
	w.planSchedule(next)
	startupReadyAt := now.Add(scheduleClockCheck)
	if recoveredFromDisk && next.Time.Before(startupReadyAt) {
		// The plugin registers before CLIProxyAPI initializes its auth manager and executors.
		if !waitForScheduledTime(startupReadyAt, stop) {
			return
		}
	}
	for {
		if !waitForScheduledTime(next.Time, stop) {
			return
		}
		now = time.Now()
		if now.Before(next.Time) {
			continue
		}
		due := latestDueSchedule(cfg, next, now)
		following, okNext := nextScheduledRun(cfg, now)
		if !okNext {
			return
		}
		if !w.advanceSchedule(following) {
			if !waitForScheduledTime(now.Add(scheduleClockCheck), stop) {
				return
			}
			continue
		}
		w.runScheduled(due, now)
		next = following
	}
}

func restoreScheduledRun(cfg pluginConfig, saved time.Time) (scheduledRun, bool) {
	if saved.IsZero() {
		return scheduledRun{}, false
	}
	var legacy scheduledRun
	for _, candidate := range nextRuns(cfg, saved.Add(-time.Nanosecond)) {
		if candidate.Time.Equal(saved) {
			return candidate, true
		}
		// Older state files saved the configured time before delays were added.
		if candidate.BaseTime.Equal(saved) {
			legacy = candidate
		}
	}
	return legacy, !legacy.Time.IsZero()
}

func (w *warmer) planSchedule(next scheduledRun) {
	w.mu.Lock()
	w.planned = next
	w.mu.Unlock()
	w.recordLog("info", "schedule.planned", "Next Codex warm-up scheduled", map[string]any{
		"configured_at": next.BaseTime.Format(time.RFC3339),
		"scheduled_at": next.Time.Format(time.RFC3339),
	})
}

func (w *warmer) advanceSchedule(following scheduledRun) bool {
	w.mu.Lock()
	pending := w.planned
	w.planned = following
	err := w.persistLocked()
	if err != nil {
		w.planned = pending
	}
	w.mu.Unlock()
	if err != nil {
		w.logStateFailure(err.Error())
		return false
	}
	w.planSchedule(following)
	return true
}

func latestDueSchedule(cfg pluginConfig, pending scheduledRun, now time.Time) scheduledRun {
	// Daily schedules only need to be scanned across the last few local dates,
	// even if the proxy was down for weeks. The saved occurrence bounds the scan.
	cursor := now.Add(-72 * time.Hour)
	if pending.Time.After(cursor) {
		cursor = pending.Time
	}
	latest := pending
	for {
		next, ok := nextScheduledRun(cfg, cursor)
		if !ok || next.Time.After(now) {
			return latest
		}
		latest = next
		cursor = next.Time
	}
}

func (w *warmer) runScheduled(next scheduledRun, now time.Time) {
	source := "schedule:" + next.ID
	fields := map[string]any{
		"source": source, "configured_at": next.BaseTime.Format(time.RFC3339), "scheduled_at": next.Time.Format(time.RFC3339),
	}
	if now.Sub(next.Time) >= time.Minute {
		w.recordLog("info", "schedule.caught_up", "Catching up on the latest scheduled Codex ping", fields)
	}
	w.recordLog("info", "schedule.triggered", "Codex warm-up schedule triggered", fields)
	if _, errRun := w.Run(source); errRun != nil {
		w.recordLog("error", "schedule.failed", "Scheduled Codex warm-up failed", fields)
	}
}

func waitForScheduledTime(scheduledAt time.Time, stop <-chan struct{}) bool {
	for {
		select {
		case <-stop:
			return false
		default:
		}
		remaining := time.Until(scheduledAt)
		if remaining <= 0 {
			return true
		}
		// macOS's monotonic clock can pause during sleep. Recheck wall time
		// after short waits so an overnight sleep can't delay a ping by hours.
		timer := time.NewTimer(min(remaining, scheduleClockCheck))
		select {
		case <-stop:
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

func nextScheduledRun(cfg pluginConfig, now time.Time) (scheduledRun, bool) {
	runs := nextRuns(cfg, now)
	if len(runs) == 0 {
		return scheduledRun{}, false
	}
	return runs[0], true
}

func (w *warmer) Run(source string) ([]warmResult, error) {
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return nil, &hostCallError{code: "warmup_in_progress", message: "a warm-up run is already in progress", httpStatus: http.StatusConflict}
	}
	cfg := cloneConfig(w.config)
	if !cfg.Enabled {
		w.mu.Unlock()
		return nil, &hostCallError{code: "plugin_disabled", message: "the plugin is disabled", httpStatus: http.StatusConflict}
	}
	if source == "manual" {
		if !w.lastManualStart.IsZero() && time.Since(w.lastManualStart) < manualRunInterval {
			w.mu.Unlock()
			return nil, &hostCallError{code: "manual_rate_limited", message: "manual warm-up may be started once per minute", httpStatus: http.StatusTooManyRequests}
		}
		w.lastManualStart = time.Now()
	}
	w.running = true
	w.lastSource = source
	w.mu.Unlock()
	w.recordLog("info", "warmup.started", "Codex credential warm-up started", map[string]any{"source": source, "model": cfg.Model})

	defer func() {
		w.mu.Lock()
		w.running = false
		w.lastRun = time.Now().UTC()
		errPersist := w.persistLocked()
		w.mu.Unlock()
		if errPersist != nil {
			w.logStateFailure(errPersist.Error())
		}
	}()

	auths, selection, errAuths := listCodexAuths()
	if errAuths != nil {
		w.recordLog("error", "warmup.auth_list_failed", "Unable to list Codex credentials", map[string]any{"source": source, "error": errAuths.Error()})
		w.recordLog("error", "warmup.finished", "Codex credential warm-up failed", map[string]any{"source": source, "credential_count": 0, "success_count": 0, "failure_count": 0, "error": errAuths.Error()})
		return nil, errAuths
	}
	w.recordLog("info", "warmup.selection", "Codex credentials selected for warm-up", map[string]any{
		"source":               source,
		"auth_total":           selection.Total,
		"codex_total":          selection.Codex,
		"selected_count":       len(auths),
		"skipped_disabled":     selection.Disabled,
		"reported_unavailable": selection.Unavailable,
		"reported_inactive":    selection.Inactive,
		"skipped_missing_id":   selection.MissingID,
	})
	if len(auths) == 0 {
		w.recordLog("warn", "warmup.no_credentials", "No eligible Codex credentials for warm-up", map[string]any{"source": source})
	}
	results := make([]warmResult, 0, len(auths))
	successCount := 0
	for index, auth := range auths {
		result := warmOneCredential(cfg, auth)
		result.CredentialNumber = index + 1
		results = append(results, result)
		level := "info"
		message := "Codex credential warm-up completed"
		if !result.Success {
			level = "warn"
			message = "Codex credential warm-up failed"
		} else {
			successCount++
		}
		w.recordLog(level, "warmup.credential", message, map[string]any{
			"source":      source,
			"credential_number": result.CredentialNumber,
			"model":       result.Model,
			"status_code": result.StatusCode,
			"error":       result.Error,
		})
	}
	w.mu.Lock()
	w.lastResults = append([]warmResult(nil), results...)
	w.mu.Unlock()
	level := "info"
	if len(results) == 0 || successCount != len(results) {
		level = "warn"
	}
	w.recordLog(level, "warmup.finished", "Codex credential warm-up finished", map[string]any{
		"source":           source,
		"credential_count": len(results),
		"success_count":    successCount,
		"failure_count":    len(results) - successCount,
	})
	return results, nil
}

func listCodexAuths() ([]pluginapi.HostAuthFileEntry, authSelection, error) {
	raw, errCall := callHost(pluginabi.MethodHostAuthList, map[string]any{})
	if errCall != nil {
		return nil, authSelection{}, errCall
	}
	var response authListResponse
	if errUnmarshal := json.Unmarshal(raw, &response); errUnmarshal != nil {
		return nil, authSelection{}, fmt.Errorf("decode credential list failed")
	}
	selection := authSelection{Total: len(response.Files)}
	auths := make([]pluginapi.HostAuthFileEntry, 0, len(response.Files))
	for _, auth := range response.Files {
		if !strings.EqualFold(strings.TrimSpace(auth.Provider), "codex") {
			continue
		}
		selection.Codex++
		switch {
		case auth.Disabled:
			selection.Disabled++
			continue
		case strings.TrimSpace(auth.ID) == "":
			selection.MissingID++
			continue
		}
		if auth.Unavailable {
			selection.Unavailable++
		}
		if !strings.EqualFold(strings.TrimSpace(auth.Status), "active") {
			selection.Inactive++
		}
		if len(auths) >= maxCredentials {
			return nil, selection, fmt.Errorf("credential count exceeds safe limit")
		}
		auths = append(auths, auth)
	}
	sort.Slice(auths, func(i, j int) bool {
		return strings.ToLower(auths[i].ID) < strings.ToLower(auths[j].ID)
	})
	return auths, selection, nil
}

func warmOneCredential(cfg pluginConfig, auth pluginapi.HostAuthFileEntry) warmResult {
	result := warmResult{AuthID: auth.ID, Label: auth.Label, Model: cfg.Model}
	body, errBody := json.Marshal(map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{{
			"role":    "user",
			"content": cfg.Prompt,
		}},
		"stream": false,
	})
	if errBody != nil {
		result.Error = "Unable to encode warm-up request"
		return result
	}
	raw, errCall := callHost(pluginabi.MethodHostModelExecute, pluginapi.HostModelExecutionRequest{
		EntryProtocol:  "openai",
		ExitProtocol:   "openai",
		Model:          cfg.Model,
		Stream:         false,
		Body:           body,
		Headers:        http.Header{"Content-Type": []string{"application/json"}},
		ForcedProvider: "codex",
		AuthID:         auth.ID,
	})
	if errCall != nil {
		result.Error = "Model execution failed"
		var statusCoder interface{ StatusCode() int }
		if errors.As(errCall, &statusCoder) && statusCoder != nil {
			result.StatusCode = statusCoder.StatusCode()
		}
		return result
	}
	var response pluginapi.HostModelExecutionResponse
	if errUnmarshal := json.Unmarshal(raw, &response); errUnmarshal != nil {
		result.Error = "Unable to decode model execution response"
		return result
	}
	result.StatusCode = response.StatusCode
	result.Success = response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices
	if !result.Success {
		result.Error = fmt.Sprintf("model execution returned HTTP %d", response.StatusCode)
	}
	return result
}

func (w *warmer) Status() warmerStatus {
	w.mu.RLock()
	defer w.mu.RUnlock()
	cfg := cloneConfig(w.config)
	next := nextRuns(cfg, time.Now())
	var lastRun *time.Time
	if !w.lastRun.IsZero() {
		value := w.lastRun
		lastRun = &value
	}
	return warmerStatus{
		Plugin:        pluginID,
		Version:       pluginVersion,
		Running:       w.running,
		Model:         cfg.Model,
		Timezone:      cfg.Timezone,
		Schedules:     next,
		LastRun:       lastRun,
		LastSource:    w.lastSource,
		LastResults:   append([]warmResult(nil), w.lastResults...),
		LogCount:      len(w.logs),
		StateError:    w.stateError,
		Configuration: cfg,
	}
}

func nextRuns(cfg pluginConfig, now time.Time) []scheduledRun {
	location, errLocation := time.LoadLocation(cfg.Timezone)
	if errLocation != nil {
		return []scheduledRun{}
	}
	current := now.In(location)
	// Advance calendar dates in UTC so gaps in the configured zone don't shift them.
	today := time.Date(current.Year(), current.Month(), current.Day(), 0, 0, 0, 0, time.UTC)
	runs := make([]scheduledRun, 0, len(cfg.Schedules))
	for _, item := range cfg.Schedules {
		if !scheduleEnabled(item) {
			continue
		}
		clock, errParse := time.Parse("15:04", item.At)
		if errParse != nil {
			continue
		}
		// A delayed run from yesterday can fall after midnight.
		for offset := -1; offset <= 2; offset++ {
			day := today.AddDate(0, 0, offset)
			baseTime := time.Date(day.Year(), day.Month(), day.Day(), clock.Hour(), clock.Minute(), 0, 0, location)
			// A local time skipped by a clock change must not run at a different time.
			if baseTime.Day() != day.Day() || baseTime.Hour() != clock.Hour() || baseTime.Minute() != clock.Minute() {
				continue
			}
			candidate := baseTime.Add(scheduleDelay(cfg, item, baseTime))
			if !candidate.After(now) {
				continue
			}
			runs = append(runs, scheduledRun{ID: item.ID, At: item.At, BaseTime: baseTime, Time: candidate})
			break
		}
	}
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Time.Before(runs[j].Time) })
	return runs
}

func scheduleDelay(cfg pluginConfig, item schedule, baseTime time.Time) time.Duration {
	// Give each occurrence a stable pseudorandom delay so reloads never move it.
	key := cfg.StateFile + "\x00" + cfg.Timezone + "\x00" + item.ID + "\x00" + baseTime.Format(time.RFC3339)
	digest := sha256.Sum256([]byte(key))
	return time.Duration(1+binary.BigEndian.Uint64(digest[:8])%10) * time.Minute
}

func (w *warmer) Logs() []logEntry {
	w.mu.RLock()
	defer w.mu.RUnlock()
	logs := make([]logEntry, len(w.logs))
	copy(logs, w.logs)
	return logs
}

func (w *warmer) recordLog(level, event, message string, fields map[string]any) {
	w.mu.Lock()
	w.appendLogLocked(level, event, message, fields)
	errPersist := w.persistLocked()
	w.mu.Unlock()
	if errPersist != nil {
		w.logStateFailure(errPersist.Error())
	}
	hostFields := sanitizeLogFields(fields)
	if hostFields == nil {
		hostFields = make(map[string]any)
	}
	hostFields["plugin_id"] = pluginID
	_, _ = callHost(pluginabi.MethodHostLog, map[string]any{
		"level":   level,
		"message": message,
		"fields":  hostFields,
	})
}

func (w *warmer) appendLogLocked(level, event, message string, fields map[string]any) {
	entry := logEntry{
		Time:    time.Now().UTC(),
		Level:   level,
		Event:   event,
		Message: message,
		Fields:  sanitizeLogFields(fields),
	}
	w.logs = append(w.logs, entry)
	limit := w.config.MaxLogEntries
	if limit <= 0 {
		limit = maxLogsDefault
	}
	if len(w.logs) > limit {
		w.logs = append([]logEntry(nil), w.logs[len(w.logs)-limit:]...)
	}
}

// Only allow known operational fields. Never log arbitrary strings or credential identifiers.
func sanitizeLogFields(fields map[string]any) map[string]any {
	if len(fields) == 0 {
		return nil
	}
	out := make(map[string]any)
	for key, value := range fields {
		switch key {
		case "schedule_count", "auth_total", "codex_total", "selected_count", "skipped_disabled",
			"reported_unavailable", "reported_inactive", "skipped_missing_id", "credential_count",
			"success_count", "failure_count", "credential_number", "status_code":
			switch value.(type) {
			case int, float64:
				out[key] = value
			}
		case "scheduled_at", "configured_at":
			if v, ok := value.(string); ok {
				if parsed, err := time.Parse(time.RFC3339, v); err == nil {
					out[key] = parsed.Format(time.RFC3339)
				}
			}
		case "source":
			if v, ok := value.(string); ok {
				if v == "manual" {
					out[key] = "manual"
				} else if v == "schedule" || strings.HasPrefix(v, "schedule:") {
					out[key] = "schedule"
				}
			}
		}
	}
	return out
}

func cloneConfig(cfg pluginConfig) pluginConfig {
	copyCfg := cfg
	copyCfg.Schedules = append([]schedule(nil), cfg.Schedules...)
	return copyCfg
}

func handleMethod(method string, raw []byte) ([]byte, error) {
	switch method {
	case pluginabi.MethodPluginRegister, pluginabi.MethodPluginReconfigure:
		var request lifecycleRequest
		if errUnmarshal := json.Unmarshal(raw, &request); errUnmarshal != nil {
			return nil, fmt.Errorf("invalid plugin lifecycle request")
		}
		cfg, errConfig := parsePluginConfig(request.ConfigYAML)
		if errConfig != nil {
			return nil, errConfig
		}
		globalWarmer.Configure(cfg)
		return okEnvelope(pluginRegistration())
	case pluginabi.MethodPluginQuiesce, pluginabi.MethodPluginShutdown:
		globalWarmer.Stop()
		return okEnvelope(map[string]any{})
	case pluginabi.MethodManagementRegister:
		return okEnvelope(managementRegistration{
			Routes: []managementRoute{
				{Method: http.MethodGet, Path: "/plugins/" + pluginID + "/status"},
				{Method: http.MethodPost, Path: "/plugins/" + pluginID + "/run"},
				{Method: http.MethodGet, Path: "/plugins/" + pluginID + "/logs"},
			},
			Resources: []managementResource{{
				Path:        "/status",
				Menu:        "Codex Quota Warmer",
				Description: "Schedules and runs Codex credential warm-up requests.",
			}},
		})
	case pluginabi.MethodManagementHandle:
		return handleManagement(raw)
	default:
		return errorEnvelope("unknown_method", "unknown method", 0), nil
	}
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: pluginabi.SchemaVersion,
		Metadata: pluginapi.Metadata{
			Name:             pluginName,
			Version:          pluginVersion,
			Author:           "Windyskr",
			GitHubRepository: "https://github.com/Windyskr/codex-5h-quota-warmer",
			ConfigFields: []pluginapi.ConfigField{
				{Name: "model", Type: pluginapi.ConfigFieldTypeString, Description: "Codex model used for each warm-up request."},
				{Name: "prompt", Type: pluginapi.ConfigFieldTypeString, Description: "Message sent to every enabled Codex credential."},
				{Name: "timezone", Type: pluginapi.ConfigFieldTypeString, Description: "IANA timezone used by the daily schedules."},
				{Name: "schedules", Type: pluginapi.ConfigFieldTypeArray, Description: "Daily schedule entries with id, at (HH:MM), and enabled."},
				{Name: "max_log_entries", Type: pluginapi.ConfigFieldTypeInteger, Description: "Maximum number of retained warm-up log entries."},
				{Name: "state_file", Type: pluginapi.ConfigFieldTypeString, Description: "Path to the persistent warm-up history JSON file."},
			},
		},
		Capabilities: registrationCapabilities{ManagementAPI: true},
	}
}

func handleManagement(raw []byte) ([]byte, error) {
	var request managementRequest
	if errUnmarshal := json.Unmarshal(raw, &request); errUnmarshal != nil {
		return nil, fmt.Errorf("invalid management request")
	}
	const base = "/v0/management/plugins/" + pluginID
	const resource = "/v0/resource/plugins/" + pluginID + "/status"
	switch request.Path {
	case resource:
		if request.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		return okEnvelope(htmlResponse(http.StatusOK, []byte(statusPageHTML)))
	case base + "/status":
		if request.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		return okEnvelope(jsonResponse(http.StatusOK, globalWarmer.Status()))
	case base + "/logs":
		if request.Method != http.MethodGet {
			return methodNotAllowed(http.MethodGet)
		}
		return okEnvelope(jsonResponse(http.StatusOK, map[string]any{"logs": globalWarmer.Logs()}))
	case base + "/run":
		if request.Method != http.MethodPost {
			return methodNotAllowed(http.MethodPost)
		}
		results, errRun := globalWarmer.Run("manual")
		if errRun != nil {
			status := http.StatusInternalServerError
			var statusCoder interface{ StatusCode() int }
			if errors.As(errRun, &statusCoder) && statusCoder != nil && statusCoder.StatusCode() > 0 {
				status = statusCoder.StatusCode()
			}
			return okEnvelope(jsonResponse(status, map[string]any{"error": errRun.Error()}))
		}
		return okEnvelope(jsonResponse(http.StatusOK, map[string]any{"results": results, "status": globalWarmer.Status()}))
	default:
		return okEnvelope(jsonResponse(http.StatusNotFound, map[string]any{"error": "route_not_found"}))
	}
}

func methodNotAllowed(allowed string) ([]byte, error) {
	response := jsonResponse(http.StatusMethodNotAllowed, map[string]any{"error": "method_not_allowed"})
	response.Headers.Set("Allow", allowed)
	return okEnvelope(response)
}

func jsonResponse(status int, value any) managementResponse {
	body, errMarshal := json.Marshal(value)
	if errMarshal != nil {
		body = []byte(`{"error":"response_encode_failed"}`)
		status = http.StatusInternalServerError
	}
	return managementResponse{
		StatusCode: status,
		Headers:    securityHeaders("application/json; charset=utf-8"),
		Body:       body,
	}
}

func htmlResponse(status int, body []byte) managementResponse {
	return managementResponse{
		StatusCode: status,
		Headers:    securityHeaders("text/html; charset=utf-8"),
		Body:       body,
	}
}

func securityHeaders(contentType string) http.Header {
	return http.Header{
		"Content-Type":           {contentType},
		"Cache-Control":          {"no-store"},
		"X-Content-Type-Options": {"nosniff"},
		"Referrer-Policy":        {"no-referrer"},
	}
}
