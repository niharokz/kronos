// Package config loads kronos.yml: paths, global settings, and the job list.
//
// Jobs keep the order they have in the file. That order decides which job
// runs first when two are due in the same minute, and the order of
// @startup jobs — the same as Taskmaster's schedule.yml.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// DefaultPath is where the container finds its config (override: KRONOS_CONFIG).
const DefaultPath = "/app/kronos.yml"

// Config is the parsed kronos.yml.
type Config struct {
	File     string
	Paths    map[string]string // absolute after Parse (relative ones resolved under paths.vault)
	Settings Settings
	Natlas   Natlas
	Jobs     []Job
	Retired  []string // jobs in the file that Kronos no longer has (left out of Jobs)
}

// Natlas is the natlas: block — the Natlas "Kronos" tab (see internal/natlas).
type Natlas struct {
	Enabled       bool   `yaml:"enabled"`        // false = no jobs.md/runs.md at all
	Default       string `yaml:"default"`        // run | dry | off for jobs without natlas:
	Hold          string `yaml:"hold"`           // "HH:MM-HH:MM": requests wait while the nightly batch runs
	ExpireMinutes int    `yaml:"expire_minutes"` // a request seen later than this after it was made expires
	MaxQueued     int    `yaml:"max_queued"`     // more waiting requests than this are refused
	KeepRuns      int    `yaml:"keep_runs"`      // runs kept in runs.md; older finished ones move to the monthly log
	PollSeconds   int    `yaml:"poll_seconds"`   // how often runs.md is checked
	Plugin        bool   `yaml:"plugin"`         // write the Natlas plugin.yml next to jobs.md (Natlas loads it from its data folder)
}

// Natlas modes of a job (jobs.<name>.natlas).
const (
	NatlasRun = "run" // real and dry runs from Natlas
	NatlasDry = "dry" // dry runs only
	NatlasOff = "off" // not offered
)

// Settings are global knobs (settings: in kronos.yml).
type Settings struct {
	TickSeconds    int  `yaml:"tick_seconds"`    // how often the scheduler wakes up
	TimeoutSeconds int  `yaml:"timeout_seconds"` // default per-job timeout
	CatchUpHours   int  `yaml:"catch_up_hours"`  // how far back a missed run is still caught up on boot
	Alerts         bool `yaml:"alerts"`          // failures → Telegram via Omnimo
}

// Job is one entry under jobs:.
type Job struct {
	Name        string         `yaml:"-"`
	Schedule    string         `yaml:"schedule"`     // cron (5 fields) | @startup | @daemon | @manual
	Title       string         `yaml:"title"`        // short name shown in Natlas (default: the job name)
	Group       string         `yaml:"group"`        // section in Natlas: start, nightly, morning, monitors, phone
	Description string         `yaml:"description"`  // one line: what the job does
	Natlas      string         `yaml:"natlas"`       // run | dry | off; empty = natlas.default
	Enabled     *bool          `yaml:"enabled"`      // default true
	Timeout     int            `yaml:"timeout"`      // seconds; 0 = settings.timeout_seconds
	CatchUp     *bool          `yaml:"catch_up"`     // default true (cron jobs only)
	SkipIfBusy  bool           `yaml:"skip_if_busy"` // cron: skip a slot while another job runs or waits
	RunAtStart  bool           `yaml:"run_at_start"` // cron: also run once when Kronos starts
	Watch       []string       `yaml:"watch"`        // also run when any of these files change
	Command     []string       `yaml:"command"`      // run a program instead of a built-in Go job
	Options     map[string]any `yaml:"options"`      // job-specific settings, read with Ctx.Int/String/...
}

// IsEnabled reports whether the job should be scheduled at all.
func (j Job) IsEnabled() bool { return j.Enabled == nil || *j.Enabled }

// CatchesUp reports whether a missed cron run is caught up on boot.
func (j Job) CatchesUp() bool { return j.CatchUp == nil || *j.CatchUp }

// DisplayTitle is title:, or the job name with spaces ("notes_backup" → "Notes backup").
func (j Job) DisplayTitle() string {
	if j.Title != "" {
		return j.Title
	}
	t := strings.ReplaceAll(j.Name, "_", " ")
	if t == "" {
		return t
	}
	return strings.ToUpper(t[:1]) + t[1:]
}

// NatlasMode is the job's natlas: mode, or the default from the natlas: block.
func (c *Config) NatlasMode(j Job) string {
	if j.Natlas != "" {
		return j.Natlas
	}
	return c.Natlas.Default
}

// defaultPaths are used for any key missing from paths: in kronos.yml. A relative path is
// resolved under vault (the notes vault mount); the host folders come from .env via compose.yml.
var defaultPaths = map[string]string{
	"vault":          "/data/notes",          // notes vault root (every relative path below lives here)
	"backups":        "/data/backups",        // .env KRONOS_BACKUP is mounted here (notes_backup)
	"server":         "/backup",              // read-only copies of host folders, one folder each (server_backup)
	"server_backups": "/data/server-backups", // .env KRONOS_SERVER_BACKUP is mounted here (server_backup)
	"google_token":   "/app/config/token.json",
	"logs":           "logs/kronos",
	"state":          "logs/kronos/state.json",
	"outbox":         "data/outbox",
	"events":         "data/event.md",
	"event_backup":   "data/event.md.bck",
	"subscriptions":  "data/subscription.md",
	"calendar":       "data/calendar.md",       // Google Calendar copy (calendar_sync writes)
	"calendar_local": "data/calendar-local.md", // your own entries (Natlas "My calendar")
	"inbox":          "inbox",
	"archive":        "archive",
	"daily":          "inbox/daily.md",
	"finance_inbox":  "data/finance/inbox",
	"natlas":         "data/kronos",          // jobs.md, runs.md, plugin.yml
	"phone_inbox":    "logs/kshan/inbox",     // messages for the phone (Kshan Inbox widget)
	"kshan_events":   "logs/kshan/events.md", // event drafts from the phone
	"watch":          "logs/watch",
}

// Load reads and validates a kronos.yml.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	return Parse(raw, path)
}

// Path returns the config file to use: $KRONOS_CONFIG or the default.
func Path() string {
	if p := os.Getenv("KRONOS_CONFIG"); p != "" { // env: KRONOS_CONFIG overrides /app/kronos.yml
		return p
	}
	return DefaultPath
}

// retiredJobs were built in once. A kronos.yml that still lists one keeps working: the entry is left out
// (Config.Retired), so an update needs no edit on the host first. One with its own command: is a normal job.
var retiredJobs = map[string]string{
	"kshan_weather": "Kshan asks for the weather itself since 0.0.10",
}

// RetiredWhy says why a job in Config.Retired is gone.
func RetiredWhy(name string) string { return retiredJobs[name] }

// Parse parses kronos.yml contents (file is used in error messages).
//
// Values may use ${KRONOS_NAME} or ${KRONOS_NAME:-default}: they are replaced by that
// container environment variable (docker-compose.yml passes it from .env), so personal
// values such as a home location stay out of kronos.yml. Only names starting with
// KRONOS_ are expanded, and only in values (never in keys).
func Parse(raw []byte, file string) (*Config, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("config %s: %v", file, err)
	}
	cfg := &Config{
		File:  file,
		Paths: map[string]string{},
		Settings: Settings{
			TickSeconds:    10,
			TimeoutSeconds: 900,
			CatchUpHours:   48,
			Alerts:         true,
		},
		Natlas: Natlas{Default: NatlasRun, Hold: "02:00-04:05", ExpireMinutes: 15, MaxQueued: 5, KeepRuns: 50, PollSeconds: 5, Plugin: true},
	}
	for k, v := range defaultPaths {
		cfg.Paths[k] = v
	}
	if len(doc.Content) == 0 { // empty file: defaults, no jobs
		_ = resolvePaths(cfg.Paths, file)
		return cfg, nil
	}
	if err := checkKeys(&doc, file); err != nil { // catch typos like "schedul:" instead of silently ignoring them
		return nil, err
	}
	expandEnv(doc.Content[0])

	var top struct {
		Paths    map[string]string `yaml:"paths"`
		Settings *Settings         `yaml:"settings"` // decoded over the defaults: unset keys keep them
		Natlas   *Natlas           `yaml:"natlas"`   // decoded over the defaults too
		Jobs     yaml.Node         `yaml:"jobs"`
	}
	top.Settings = &cfg.Settings
	top.Natlas = &cfg.Natlas
	if err := doc.Decode(&top); err != nil {
		return nil, fmt.Errorf("config %s: %v", file, err)
	}
	for k, v := range top.Paths {
		cfg.Paths[k] = v
	}
	if err := resolvePaths(cfg.Paths, file); err != nil {
		return nil, err
	}
	if cfg.Settings.TickSeconds < 1 {
		cfg.Settings.TickSeconds = 10
	}
	if err := cfg.Natlas.check(file); err != nil {
		return nil, err
	}

	if top.Jobs.Kind != 0 && top.Jobs.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("config %s: jobs must be a mapping of job name → settings", file)
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(top.Jobs.Content); i += 2 {
		name := top.Jobs.Content[i].Value
		var j Job
		if err := top.Jobs.Content[i+1].Decode(&j); err != nil {
			return nil, fmt.Errorf("config %s: job %q: %v", file, name, err)
		}
		if seen[name] {
			return nil, fmt.Errorf("config %s: job %q is listed twice", file, name)
		}
		seen[name] = true
		j.Name = name
		if _, gone := retiredJobs[name]; gone && len(j.Command) == 0 {
			cfg.Retired = append(cfg.Retired, name)
			continue
		}
		if j.Schedule == "" {
			return nil, fmt.Errorf("config %s: job %q has no schedule", file, name)
		}
		switch j.Natlas {
		case "", NatlasRun, NatlasDry, NatlasOff:
		default:
			return nil, fmt.Errorf("config %s: job %q: natlas must be run, dry or off (got %q)", file, name, j.Natlas)
		}
		for i, w := range j.Watch { // relative watch paths live in the vault too
			if w != "" && !filepath.IsAbs(w) {
				j.Watch[i] = filepath.Join(cfg.Paths["vault"], w)
			}
		}
		cfg.Jobs = append(cfg.Jobs, j)
	}
	return cfg, nil
}

// resolvePaths makes every relative path absolute under vault (which must be absolute).
// An empty value stays empty (= switched off, for optional paths).
func resolvePaths(paths map[string]string, file string) error {
	vault := paths["vault"]
	if !filepath.IsAbs(vault) {
		return fmt.Errorf("config %s: paths.vault must be an absolute path (got %q)", file, vault)
	}
	for k, v := range paths {
		if v != "" && !filepath.IsAbs(v) {
			paths[k] = filepath.Join(vault, v)
		}
	}
	return nil
}

// check validates the natlas: block.
func (n *Natlas) check(file string) error {
	switch n.Default {
	case NatlasRun, NatlasDry, NatlasOff:
	default:
		return fmt.Errorf("config %s: natlas.default must be run, dry or off (got %q)", file, n.Default)
	}
	if n.Hold != "" {
		if _, _, err := ParseHold(n.Hold); err != nil {
			return fmt.Errorf("config %s: natlas.hold: %v", file, err)
		}
	}
	if n.ExpireMinutes < 1 || n.MaxQueued < 1 || n.KeepRuns < 1 || n.PollSeconds < 1 {
		return fmt.Errorf("config %s: natlas expire_minutes, max_queued, keep_runs and poll_seconds must be at least 1", file)
	}
	return nil
}

// ParseHold parses "HH:MM-HH:MM" into minutes after midnight (the end may be past midnight).
func ParseHold(s string) (start, end int, err error) {
	a, b, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, fmt.Errorf("want HH:MM-HH:MM, got %q", s)
	}
	if start, err = clock(a); err == nil {
		end, err = clock(b)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("want HH:MM-HH:MM, got %q", s)
	}
	return start, end, nil
}

// clock parses "HH:MM" into minutes after midnight.
func clock(s string) (int, error) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("bad time %q", s)
	}
	return hh*60 + mm, nil
}

// envRef matches ${KRONOS_NAME} and ${KRONOS_NAME:-default}.
var envRef = regexp.MustCompile(`\$\{(KRONOS_[A-Z0-9_]+)(?::-([^}]*))?\}`)

// expandEnv replaces ${KRONOS_…} in every scalar value below n (mapping keys are left alone).
// A plain (unquoted) scalar is re-typed after expansion, so ${KRONOS_MAX} → 12.5 is a number
// and an unset variable without a default is null (the job then uses its own default).
func expandEnv(n *yaml.Node) {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			expandEnv(c)
		}
	case yaml.MappingNode:
		for i := 1; i < len(n.Content); i += 2 {
			expandEnv(n.Content[i])
		}
	case yaml.ScalarNode:
		if !envRef.MatchString(n.Value) {
			return
		}
		n.Value = envRef.ReplaceAllStringFunc(n.Value, func(ref string) string {
			m := envRef.FindStringSubmatch(ref)
			if v := os.Getenv(m[1]); v != "" { // env: KRONOS_* from docker-compose.yml environment:
				return v
			}
			return m[2]
		})
		if n.Style == 0 {
			n.Tag = "" // resolve again: number, bool, or null when empty
		}
	}
}

// Allowed keys at each level of kronos.yml. paths: and options: are free-form
// (extra paths are passed to script jobs as KRONOS_<NAME>).
var (
	topKeys      = keySet("paths", "settings", "natlas", "jobs")
	settingsKeys = keySet("tick_seconds", "timeout_seconds", "catch_up_hours", "alerts")
	natlasKeys   = keySet("enabled", "default", "hold", "expire_minutes", "max_queued", "keep_runs", "poll_seconds", "plugin")
	jobKeys      = keySet("schedule", "title", "group", "description", "natlas", "enabled", "timeout", "catch_up", "skip_if_busy", "run_at_start", "watch", "command", "options")
)

// keySet builds a lookup set of allowed keys.
func keySet(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// checkKeys rejects unknown keys at the top level, under settings: and in
// each job, so a misspelt key fails loudly instead of being ignored.
func checkKeys(doc *yaml.Node, file string) error {
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return fmt.Errorf("config %s: top level must be a mapping (paths, settings, jobs)", file)
	}
	if err := unknownKey(root, topKeys, file, "top level"); err != nil {
		return err
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i].Value, root.Content[i+1]
		switch {
		case key == "settings" && val.Kind == yaml.MappingNode:
			if err := unknownKey(val, settingsKeys, file, "settings"); err != nil {
				return err
			}
		case key == "natlas" && val.Kind == yaml.MappingNode:
			if err := unknownKey(val, natlasKeys, file, "natlas"); err != nil {
				return err
			}
		case key == "jobs" && val.Kind == yaml.MappingNode:
			for j := 0; j+1 < len(val.Content); j += 2 {
				if body := val.Content[j+1]; body.Kind == yaml.MappingNode {
					if err := unknownKey(body, jobKeys, file, fmt.Sprintf("job %q", val.Content[j].Value)); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

// unknownKey reports the first key of m that is not allowed.
func unknownKey(m *yaml.Node, allowed map[string]bool, file, where string) error {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if k := m.Content[i]; !allowed[k.Value] {
			return fmt.Errorf("config %s: line %d: unknown key %q in %s", file, k.Line, k.Value, where)
		}
	}
	return nil
}

// Job returns the named job's config.
func (c *Config) Job(name string) (Job, bool) {
	for _, j := range c.Jobs {
		if j.Name == name {
			return j, true
		}
	}
	return Job{}, false
}

// ── Job options (options: under a job) ─────────────────────────────────

// Int returns options[key] as an int, or def.
func (j Job) Int(key string, def int) int {
	switch v := j.Options[key].(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return def
}

// String returns options[key] as a string, or def.
func (j Job) String(key, def string) string {
	if v, ok := j.Options[key]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return def
}

// Bool returns options[key] as a bool, or def.
func (j Job) Bool(key string, def bool) bool {
	if v, ok := j.Options[key].(bool); ok {
		return v
	}
	return def
}

// Strings returns options[key] as a list of strings, or def.
func (j Job) Strings(key string, def []string) []string {
	list, ok := j.Options[key].([]any)
	if !ok {
		return def
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		out = append(out, fmt.Sprint(v))
	}
	return out
}
