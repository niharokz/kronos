package natlas

import (
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Statuses of a job in jobs.md.
const (
	JobOK      = "ok"
	JobFail    = "fail"
	JobSkip    = "skip"
	JobRunning = "running"
	JobNever   = "never"
)

// Statuses of a request in runs.md.
const (
	RunQueued  = "queued"
	RunRunning = "running"
	RunDone    = "done"
	RunFailed  = "failed"
	RunRefused = "refused"
	RunExpired = "expired"
)

// Source is the only accepted runs.md source.
const Source = "natlas"

// JobFields are the keys of one jobs.md record, in order.
var JobFields = []string{"id", "title", "group", "description", "schedule", "cron", "enabled",
	"natlas_run", "natlas_mode", "next_run", "last_run", "last_status", "last_ok", "duration_s",
	"last_error", "log_tail", "updated"}

// RequestFields are the keys Natlas writes into a new runs.md record.
var RequestFields = []string{"id", "job", "dry_run", "requested", "source", "status"}

// ResultFields are the keys Kronos adds to a runs.md record.
var ResultFields = []string{"note", "started", "finished", "duration_s", "summary", "log_tail"}

// finished reports a final runs.md status.
func finished(status string) bool {
	switch status {
	case RunDone, RunFailed, RunRefused, RunExpired:
		return true
	}
	return false
}

// has reports whether list contains s.
func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ValidatePlugin checks a Natlas plugin.yml against this contract (Natlas 1.0.4 `view: jobs`) and returns the problems.
func ValidatePlugin(raw []byte) []string {
	type field struct {
		Key     string `yaml:"key"`
		Default any    `yaml:"default"`
	}
	var p struct {
		View string `yaml:"view"`
		File string `yaml:"file"`
		Jobs *struct {
			List    string            `yaml:"list"`
			Runs    string            `yaml:"runs"`
			Fields  map[string]string `yaml:"fields"`
			Run     map[string]string `yaml:"run"`
			Request map[string]any    `yaml:"request"`
		} `yaml:"jobs"`
		Collections []struct {
			ID       string  `yaml:"id"`
			File     string  `yaml:"file"`
			Path     string  `yaml:"path"`
			ReadOnly bool    `yaml:"readonly"`
			IDFrom   string  `yaml:"id_from"`
			Fields   []field `yaml:"fields"`
			Actions  []any   `yaml:"actions"`
		} `yaml:"collections"`
	}
	if err := yaml.Unmarshal(raw, &p); err != nil {
		return []string{"plugin.yml: " + err.Error()}
	}
	var probs []string
	bad := func(f string, a ...any) { probs = append(probs, fmt.Sprintf(f, a...)) }
	if p.View != "jobs" {
		bad("view must be jobs (got %q)", p.View)
	}
	if p.File != "kronos/runs.md" {
		bad("file must be kronos/runs.md (got %q)", p.File)
	}
	switch {
	case p.Jobs == nil:
		bad("the jobs: block is missing")
	default:
		if p.Jobs.List != "jobs" || p.Jobs.Runs != "runs" {
			bad("jobs: want list: jobs and runs: runs")
		}
		if len(p.Jobs.Fields) > 0 || len(p.Jobs.Run) > 0 {
			bad("jobs: keep Natlas's default role names (no fields:/run: mapping), they are the contract's field names")
		}
		keys := make([]string, 0, len(p.Jobs.Request))
		for k := range p.Jobs.Request {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if strings.Join(keys, ",") != "source,status" || p.Jobs.Request["status"] != RunQueued || p.Jobs.Request["source"] != Source {
			bad("jobs.request must be exactly { status: queued, source: natlas }")
		}
	}
	seen := map[string]bool{}
	for _, c := range p.Collections {
		seen[c.ID] = true
		if len(c.Actions) > 0 {
			bad("collection %s: no actions (Natlas adds requests through the jobs view)", c.ID)
		}
		switch c.ID {
		case "jobs":
			if c.File != "kronos/jobs.md" || c.Path != "jobs" || !c.ReadOnly {
				bad("collection jobs: want file kronos/jobs.md, path jobs, readonly true")
			}
			for _, f := range c.Fields {
				if !has(JobFields, f.Key) {
					bad("collection jobs: field %q is not in jobs.md", f.Key)
				}
			}
		case "runs":
			if c.Path != "runs" || c.File != "" || c.ReadOnly {
				bad("collection runs: want path runs, no file (the plugin's own), not readonly (Natlas adds requests)")
			}
			if c.IDFrom != "job" {
				bad("collection runs: want id_from: job")
			}
			for _, f := range c.Fields {
				switch {
				case f.Key != "id" && !has(RequestFields, f.Key) && !has(ResultFields, f.Key):
					bad("collection runs: field %q is not in runs.md", f.Key)
				case f.Default != nil && !(f.Key == "status" && f.Default == RunQueued):
					bad("collection runs: field %q must have no default (only status: queued)", f.Key)
				}
			}
		default:
			bad("unknown collection %q (want jobs and runs)", c.ID)
		}
	}
	for _, id := range []string{"jobs", "runs"} {
		if !seen[id] {
			bad("collection %s is missing", id)
		}
	}
	return probs
}
