package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"gitlab.com/niharokz/kronos/internal/config"
)

// --now sets a fake clock and needs --dry-run.
func TestTestOptions(t *testing.T) {
	o, err := testOptions(true, "2026-11-30 19:00")
	if err != nil || !o.DryRun || o.Now.Format("2006-01-02 15:04") != "2026-11-30 19:00" {
		t.Errorf("dry run with --now: %+v %v", o, err)
	}
	if o, err := testOptions(false, ""); err != nil || o.DryRun || !o.Now.IsZero() {
		t.Errorf("plain run: %+v %v", o, err)
	}
	if _, err := testOptions(false, "2026-11-30 19:00"); err == nil {
		t.Error("fake clock on real data accepted")
	}
	if _, err := testOptions(true, "30/11 19:00"); err == nil {
		t.Error("bad --now layout accepted")
	}
}

// listed is the output of `kronos list` by line, and by job with the columns split.
func listed(t *testing.T, cfg *config.Config, verbose bool) (lines []string, jobs map[string][]string) {
	t.Helper()
	var out strings.Builder
	list(cfg, verbose, &out)
	jobs = map[string][]string{}
	lines = strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	for _, l := range lines {
		cols := regexp.MustCompile(" {2,}").Split(l, -1)
		jobs[cols[0]] = cols
	}
	return lines, jobs
}

// kronos list: five short columns, the schedule in words; -v adds the cron and the description.
func TestList(t *testing.T) {
	cfg, err := config.Parse([]byte(`
jobs:
  notes_backup: {schedule: "55 3 * * *", description: "Back up the vault."}
  watch_domains: {schedule: "35 11 * * 1", description: "Domains.", enabled: false}
  kshan_weather: {schedule: "20 5-23 * * *", description: "Weather.", run_at_start: true, watch: [a.md]}
  broken: {schedule: "0 9 * *", description: "Bad cron.", command: ["true"]}
  nobody: {schedule: "@manual", description: "Not registered."}
`), "test")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Paths["state"] = filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(cfg.Paths["state"], []byte(`{"jobs":{"notes_backup":{"last_run":"2026-12-25T03:55:00Z","last_status":"ok"},
		"watch_domains":{"last_run":"2026-12-21T11:35:00Z","last_status":"FAIL"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	next := regexp.MustCompile(`^[A-Z][a-z]{2} \d\d [A-Z][a-z]{2} \d\d:\d\d$`)
	want := map[string][]string{ // NEXT "" = a date
		"JOB":           {"JOB", "STATUS", "LAST RUN", "NEXT", "WHEN", "CRON", "DESCRIPTION"},
		"notes_backup":  {"notes_backup", "ok", "25 Dec 03:55", "", "daily 03:55", "55 3 * * *", "Back up the vault."},
		"watch_domains": {"watch_domains", "FAIL", "21 Dec 11:35", "disabled", "Mon 11:35", "35 11 * * 1", "Domains."},
		"kshan_weather": {"kshan_weather", "-", "-", "", "hourly at :20, 05:20–23:20, at start, on change", "20 5-23 * * *", "Weather."},
		"broken":        {"broken", "-", "-", "INVALID", "0 9 * *", "0 9 * *", "Bad cron."},
		"nobody":        {"nobody", "NO JOB", "-", "-", "on request", "@manual", "Not registered."},
	}
	for _, verbose := range []bool{false, true} {
		lines, jobs := listed(t, cfg, verbose)
		if len(lines) != len(want) {
			t.Errorf("verbose %v: %d lines, want %d", verbose, len(lines), len(want))
		}
		for name, w := range want {
			if !verbose {
				w = w[:5]
			}
			got := jobs[name]
			if len(got) != len(w) {
				t.Errorf("verbose %v: %q, want %q", verbose, got, w)
				continue
			}
			for i := range w {
				if ok := got[i] == w[i]; !ok && !(w[i] == "" && next.MatchString(got[i])) {
					t.Errorf("verbose %v, %s: column %d is %q, want %q", verbose, name, i+1, got[i], w[i])
				}
			}
		}
	}
}

// Every job of kronos.yml.example has its schedule in words, on a line that fits a terminal.
func TestListExample(t *testing.T) {
	raw, err := os.ReadFile("../../kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(raw, "kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	state := `{"jobs":{"x":{}` // every job has run, so that all columns are filled
	for _, j := range cfg.Jobs {
		state += `,"` + j.Name + `":{"last_run":"2026-12-25T03:55:00Z","last_status":"FAIL"}`
	}
	cfg.Paths["state"] = filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(cfg.Paths["state"], []byte(state+"}}"), 0o600); err != nil {
		t.Fatal(err)
	}
	lines, jobs := listed(t, cfg, false)
	if len(lines) != len(cfg.Jobs)+1 {
		t.Errorf("%d lines for %d jobs", len(lines), len(cfg.Jobs))
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(l); n > 120 {
			t.Errorf("%d characters: %s", n, l)
		}
	}
	if when := jobs["weekly_digest"][4]; when != "Sun 09:15" {
		t.Errorf("weekly_digest: WHEN %q", when)
	}
	for _, j := range cfg.Jobs {
		if when := jobs[j.Name][4]; strings.ContainsAny(when, "*@") || strings.HasPrefix(when, j.Schedule) {
			t.Errorf("%s: WHEN is raw cron: %q", j.Name, when)
		}
	}
}
