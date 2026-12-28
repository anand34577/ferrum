// Package services provides an opt-in, deployment-defined application catalog.
// The HTTP API never accepts probe URLs, commands, arguments or file paths.
package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const maxBody = 1 << 20
const pollInterval = 30 * time.Second
const versionInterval = 5 * time.Minute
const actionTimeout = 10 * time.Minute

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
var ErrBusy = errors.New("another service operation is running")
var ErrAction = errors.New("action unavailable")

// Source reads a bounded text or JSON value from a deployment-configured URL
// or local file. Pointer is a JSON pointer (empty means a plain text value).
type Source struct {
	URL              string `yaml:"url"`
	File             string `yaml:"file"`
	Pointer          string `yaml:"pointer"`
	TimestampPointer string `yaml:"timestampPointer"`
	MaxAgeSeconds    int    `yaml:"maxAgeSeconds"`
}

// Spec is read only from the server configuration, not from end-user input.
type Spec struct {
	ID             string `yaml:"id"`
	Name           string `yaml:"name"`
	ConnectionID   string `yaml:"connectionId"`
	GuestID        int    `yaml:"guestId"`
	Link           string `yaml:"link"`
	HealthURL      string `yaml:"healthUrl"`
	HealthStatus   int    `yaml:"healthStatus"`
	HealthContains string `yaml:"healthContains"`
	Installed      Source `yaml:"installed"`
	Latest         Source `yaml:"latest"`
	// UpdateState is optional, e.g. a field from a release-check report.
	// Accepts only "ok", "update", "error" or "unknown".
	UpdateState Source              `yaml:"updateState"`
	Actions     map[string][]string `yaml:"actions"`
}

type Operation struct {
	Action     string     `json:"action"`
	Outcome    string     `json:"outcome"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

type Status struct {
	ID                string     `json:"id"`
	Name              string     `json:"name"`
	ConnectionID      string     `json:"connectionId,omitempty"`
	GuestID           int        `json:"guestId,omitempty"`
	Link              string     `json:"link,omitempty"`
	Health            string     `json:"health"`
	CheckedAt         *time.Time `json:"checkedAt,omitempty"`
	LatencyMS         int64      `json:"latencyMs"`
	Installed         string     `json:"installed,omitempty"`
	Latest            string     `json:"latest,omitempty"`
	Updates           string     `json:"updates"`
	VersionsCheckedAt *time.Time `json:"versionsCheckedAt,omitempty"`
	Actions           []string   `json:"actions"`
	Operation         *Operation `json:"operation,omitempty"`
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && u.Fragment == "" && u.RawQuery == "" &&
		!strings.ContainsAny(raw, "\r\n\t")
}

func (s Source) empty() bool { return s.URL == "" && s.File == "" }
func (s Source) validate() bool {
	if s.empty() {
		return s.Pointer == "" && s.TimestampPointer == "" && s.MaxAgeSeconds == 0
	}
	return (s.URL == "" || validURL(s.URL)) && (s.File == "" || filepath.IsAbs(s.File)) &&
		(s.URL == "" || s.File == "") && (s.Pointer == "" || strings.HasPrefix(s.Pointer, "/")) &&
		(s.TimestampPointer == "" || strings.HasPrefix(s.TimestampPointer, "/")) && s.MaxAgeSeconds >= 0 && s.MaxAgeSeconds <= 604800 &&
		(s.TimestampPointer == "" || s.MaxAgeSeconds > 0) && (s.MaxAgeSeconds == 0 || s.TimestampPointer != "" || s.File != "")
}

// Validate rejects configuration mistakes; it does not grant filesystem or
// network permissions. Config ownership and command permissions are the
// deployment administrator's responsibility.
func Validate(specs []Spec) error {
	if len(specs) > 64 {
		return errors.New("at most 64 services may be configured")
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if !idPattern.MatchString(s.ID) || seen[s.ID] || strings.TrimSpace(s.Name) == "" || len(s.Name) > 128 || s.GuestID < 0 ||
			(s.GuestID != 0 && s.ConnectionID == "") {
			return errors.New("invalid or duplicate service ID, name or guest")
		}
		seen[s.ID] = true
		if (s.Link != "" && !validURL(s.Link)) || (s.HealthURL != "" && !validURL(s.HealthURL)) ||
			(s.HealthStatus != 0 && (s.HealthStatus < 100 || s.HealthStatus > 599)) ||
			len(s.HealthContains) > 4096 || !s.Installed.validate() || !s.Latest.validate() || !s.UpdateState.validate() {
			return fmt.Errorf("invalid endpoint or source for service %s", s.ID)
		}
		for action, argv := range s.Actions {
			switch action {
			case "start", "stop", "restart", "check", "update":
			default:
				return fmt.Errorf("unsupported action for %s", s.ID)
			}
			if len(argv) == 0 || len(argv) > 32 || !filepath.IsAbs(argv[0]) {
				return fmt.Errorf("action for %s requires an absolute executable", s.ID)
			}
			for _, arg := range argv {
				if len(arg) > 4096 || strings.ContainsRune(arg, 0) {
					return fmt.Errorf("invalid action argument for %s", s.ID)
				}
			}
		}
	}
	return nil
}

type job struct {
	id, action string
	argv       []string
	done       func(string)
}

type Manager struct {
	specs   []Spec
	client  *http.Client
	mu      sync.RWMutex
	rows    map[string]Status
	busy    bool
	jobs    chan job
	refresh chan struct{}
	notify  func(context.Context, string, string)
}

func New(specs []Spec, notify func(context.Context, string, string)) *Manager {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// Do not leak local probes through an environment-configured HTTP proxy.
	tr.Proxy = nil
	m := &Manager{specs: specs, client: &http.Client{Transport: tr, Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		rows: map[string]Status{}, jobs: make(chan job, 1), refresh: make(chan struct{}, 1), notify: notify}
	for _, s := range specs {
		actions := []string{}
		for a := range s.Actions {
			actions = append(actions, a)
		}
		sort.Strings(actions)
		m.rows[s.ID] = Status{ID: s.ID, Name: s.Name, ConnectionID: s.ConnectionID, GuestID: s.GuestID, Link: s.Link, Health: "unknown", Updates: "unknown", Actions: actions}
	}
	return m
}

func (m *Manager) List() []Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Status, 0, len(m.specs))
	for _, s := range m.specs {
		row := m.rows[s.ID]
		row.Actions = append([]string{}, row.Actions...)
		if row.Operation != nil {
			op := *row.Operation
			row.Operation = &op
		}
		out = append(out, row)
	}
	return out
}

func (m *Manager) Start(id, action string, done func(string)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var argv []string
	for _, s := range m.specs {
		if s.ID == id {
			argv = s.Actions[action]
			break
		}
	}
	if len(argv) == 0 {
		return ErrAction
	}
	if m.busy {
		return ErrBusy
	}
	m.busy = true
	row := m.rows[id]
	row.Operation = &Operation{Action: action, Outcome: "running", StartedAt: time.Now().UTC()}
	m.rows[id] = row
	m.jobs <- job{id, action, append([]string(nil), argv...), done}
	return nil
}

// Run is tied to server shutdown. One action at a time avoids concurrently
// recreating a guest, updating its dependencies, or racing its backup.
func (m *Manager) Run(ctx context.Context) {
	if len(m.specs) == 0 {
		return
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		lastVersions := time.Time{}
		for {
			versions := time.Since(lastVersions) >= versionInterval
			if versions {
				lastVersions = time.Now()
			}
			m.poll(ctx, versions)
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-m.refresh:
				lastVersions = time.Time{}
			}
		}
	})
	defer wg.Wait()
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-m.jobs:
			actionCtx, cancel := context.WithTimeout(ctx, actionTimeout)
			cmd := exec.CommandContext(actionCtx, j.argv[0], j.argv[1:]...)
			// Commands are literal administrator-defined argv, never interpreted by
			// a shell here. No server API keys or OIDC secrets inherited in env.
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C.UTF-8"}
			err := cmd.Run()
			outcome := "succeeded"
			if actionCtx.Err() != nil {
				outcome = "unknown"
			} else if err != nil {
				outcome = "failed"
			}
			cancel()
			now := time.Now().UTC()
			m.mu.Lock()
			row := m.rows[j.id]
			row.Operation = &Operation{Action: j.action, Outcome: outcome, StartedAt: row.Operation.StartedAt, FinishedAt: &now}
			m.rows[j.id] = row
			m.busy = false
			m.mu.Unlock()
			if j.done != nil {
				j.done(outcome)
			}
			select {
			case m.refresh <- struct{}{}:
			default:
			}
		}
	}
}

func (m *Manager) poll(ctx context.Context, versions bool) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, s := range m.specs {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case sem <- struct{}{}:
		}
		wg.Go(func() { defer func() { <-sem }(); m.pollOne(ctx, s, versions) })
	}
	wg.Wait()
}

func (m *Manager) pollOne(ctx context.Context, s Spec, versions bool) {
	health := "unknown"
	var checked *time.Time
	var latency int64
	if s.HealthURL != "" {
		start := time.Now()
		body, code, err := m.fetch(ctx, s.HealthURL)
		now := time.Now().UTC()
		checked = &now
		latency = time.Since(start).Milliseconds()
		want := s.HealthStatus
		if want == 0 {
			want = 200
		}
		if err == nil && code == want && strings.Contains(string(body), s.HealthContains) {
			health = "healthy"
		} else {
			health = "unhealthy"
		}
	}
	installed, latest, updates := "", "", "unknown"
	var versionAt *time.Time
	if versions && (!s.Installed.empty() || !s.Latest.empty() || !s.UpdateState.empty()) {
		var ok1, ok2, ok3 bool
		installed, ok1 = m.value(ctx, s.Installed)
		latest, ok2 = m.value(ctx, s.Latest)
		explicit, ok3 := m.value(ctx, s.UpdateState)
		if !ok1 || !ok2 || !ok3 {
			updates = "error"
		} else if !s.UpdateState.empty() {
			switch explicit {
			case "ok", "update", "unknown", "error":
				updates = explicit
			default:
				updates = "error"
			}
		} else if installed != "" && latest != "" {
			// Different tags/digests need not be newer. Never infer ordering.
			if installed == latest {
				updates = "ok"
			} else {
				updates = "different"
			}
		}
		now := time.Now().UTC()
		versionAt = &now
	}
	m.mu.Lock()
	row := m.rows[s.ID]
	oldHealth, oldUpdates := row.Health, row.Updates
	row.Health, row.CheckedAt, row.LatencyMS = health, checked, latency
	if versions {
		row.Installed, row.Latest, row.Updates, row.VersionsCheckedAt = installed, latest, updates, versionAt
	}
	m.rows[s.ID] = row
	m.mu.Unlock()
	if m.notify != nil && ctx.Err() == nil {
		if oldHealth != "unknown" && health != oldHealth {
			m.notify(ctx, "Service health changed", s.Name+": "+health)
		}
		if versions && updates == "update" && oldUpdates != "update" {
			m.notify(ctx, "Service update available", s.Name+" has an available update")
		}
	}
}

func (m *Manager) fetch(ctx context.Context, raw string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := bounded(resp.Body)
	return b, resp.StatusCode, err
}

func bounded(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBody+1))
	if len(b) > maxBody {
		return nil, errors.New("source exceeds size limit")
	}
	return b, err
}

func (m *Manager) value(ctx context.Context, s Source) (string, bool) {
	if s.empty() {
		return "", true
	}
	var b []byte
	var err error
	var modified time.Time
	if s.URL != "" {
		var code int
		b, code, err = m.fetch(ctx, s.URL)
		if code != 200 {
			return "", false
		}
	} else {
		// Reject named pipes/devices; files are deployment-controlled.
		info, e := os.Stat(s.File)
		if e != nil || !info.Mode().IsRegular() {
			return "", false
		}
		f, e := os.Open(s.File)
		if e != nil {
			return "", false
		}
		opened, e := f.Stat()
		if e != nil || !opened.Mode().IsRegular() {
			_ = f.Close()
			return "", false
		}
		modified = opened.ModTime()
		b, err = bounded(f)
		_ = f.Close()
	}
	if err != nil {
		return "", false
	}
	if s.Pointer != "" || s.TimestampPointer != "" {
		var decoded any
		if json.Unmarshal(b, &decoded) != nil {
			return "", false
		}
		if s.TimestampPointer != "" {
			stamp, ok := jsonString(decoded, s.TimestampPointer)
			if !ok {
				return "", false
			}
			modified, err = time.Parse(time.RFC3339, stamp)
			if err != nil {
				return "", false
			}
		}
		if s.Pointer != "" {
			value, ok := jsonString(decoded, s.Pointer)
			if !ok {
				return "", false
			}
			b = []byte(value)
		}
	}
	if s.MaxAgeSeconds > 0 {
		age := time.Since(modified)
		if modified.IsZero() || age < -time.Minute || age > time.Duration(s.MaxAgeSeconds)*time.Second {
			return "", false
		}
	}
	v := strings.TrimSpace(string(b))
	if v == "" || len(v) > 128 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return "", false
	}
	return v, true
}

// jsonString evaluates a JSON pointer against objects and arrays.
func jsonString(v any, pointer string) (string, bool) {
	for _, part := range strings.Split(pointer[1:], "/") {
		key := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		switch obj := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = obj[key]
			if !ok {
				return "", false
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(obj) || strconv.Itoa(i) != key {
				return "", false
			}
			v = obj[i]
		default:
			return "", false
		}
	}
	str, ok := v.(string)
	return str, ok
}
