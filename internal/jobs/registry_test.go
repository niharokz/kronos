package jobs

import (
	"os"
	"sort"
	"strings"
	"testing"

	_ "gitlab.com/niharokz/kronos/internal/backup" // every module's jobs are listed in the example
	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	_ "gitlab.com/niharokz/kronos/internal/kshan"
	_ "gitlab.com/niharokz/kronos/internal/watch"
)

// kronos.yml.example is the list of built-in jobs: adding or removing a job
// file only needs its entry there, no list to keep in sync here.
func TestExampleConfigMatchesRegisteredJobs(t *testing.T) {
	raw, err := os.ReadFile("../../kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(raw, "kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	var listed []string
	for _, j := range cfg.Jobs {
		if len(j.Command) == 0 { // script jobs have no Go code
			listed = append(listed, j.Name)
		}
	}
	sort.Strings(listed)
	if got, want := strings.Join(job.Names(), ","), strings.Join(listed, ","); got != want {
		t.Errorf("registered jobs:   %s\nkronos.yml.example: %s", got, want)
	}
}

// The default configuration is exactly these 19 jobs, in run order (Natlas hold unchanged).
func TestDefaultSchedule(t *testing.T) {
	raw, err := os.ReadFile("../../kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(raw, "kronos.yml.example")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"restarted|@startup|start",
		"inbox_archive|15 2 * * *|nightly",
		"event_archive|25 2 * * *|nightly",
		"subscription_update|35 2 * * *|nightly",
		"arthik_subscriptions|45 2 * * *|nightly",
		"event_update|55 2 * * *|nightly",
		"calendar_sync|15 3,13 * * *|nightly",
		"daily_update|35 3 * * *|nightly",
		"archive_rollover|45 3 1 1 *|nightly",
		"notes_backup|55 3 * * *|nightly",
		"vault_check|58 3 * * *|nightly",
		"server_backup|1 4 * * *|nightly",
		"nimo_briefing|40 5 * * *|morning",
		"weekly_digest|15 9 * * 0|monitors",
		"watch_rewards|40 9,15,21 * * *|monitors",
		"watch_gold|15 11 * * *|monitors",
		"watch_domains|35 11 * * 1|monitors",
		"kshan_events|17 * * * *|phone|watch /data/notes/logs/kshan/events.md",
		"kshan_weather|20 5-23 * * *|phone|at start|watch /data/notes/logs/kshan/weather/location.md",
	}
	var got []string
	for _, j := range cfg.Jobs {
		s := j.Name + "|" + j.Schedule + "|" + j.Group
		if j.RunAtStart {
			s += "|at start"
		}
		for _, w := range j.Watch {
			s += "|watch " + w
		}
		if !j.IsEnabled() {
			s += "|off"
		}
		got = append(got, s)
	}
	if len(got) != 19 || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%d jobs:\n%s\nwant:\n%s", len(got), strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if j, _ := cfg.Job("vault_check"); cfg.NatlasMode(j) != config.NatlasRun {
		t.Errorf("vault_check natlas mode %q", cfg.NatlasMode(j))
	}
	if j, _ := cfg.Job("weekly_digest"); j.Natlas != config.NatlasRun || j.Title != "Weekly digest" {
		t.Errorf("weekly_digest natlas mode %q, title %q", j.Natlas, j.Title)
	}
	if cfg.Natlas.Hold != "02:00-04:05" {
		t.Errorf("natlas.hold %q", cfg.Natlas.Hold)
	}
}
