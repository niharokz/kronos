package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/scheduler"
)

const digestJobs = `
settings: { alerts: false }
jobs:
  calendar_sync: { schedule: "15 3,13 * * *", title: Google Calendar sync }
  weekly_digest: { schedule: "15 9 * * 0", title: Weekly digest }
  watch_gold: { schedule: "15 11 * * *", title: Gold rate }
  notes_backup: { schedule: "55 3 * * *", title: Notes backup }
  broken: { schedule: "@manual", title: Broken script, command: [sh, -c, "echo no disk >&2; exit 3"] }
`

// ownStart is the digest's own START line: it is in the log before the job reads it.
const ownStart = "[2026-12-27 09:15:00] [START] [weekly_digest] Telegram summary.\n"

// A week with two failures of one job, then good runs, and one job that fails at the end.
const badWeek = `[2026-12-22 03:15:00] [START] [calendar_sync] Copies the calendars.
[2026-12-22 03:15:04] [FAIL ] [calendar_sync] calendar service unavailable
[2026-12-23 03:55:00] [START] [notes_backup] Packs the vault.
[2026-12-23 03:55:09] [ OK  ] [notes_backup] Completed
[2026-12-24 03:15:00] [START] [calendar_sync] Copies the calendars.
[2026-12-24 03:15:03] [FAIL ] [calendar_sync] token refresh failed
second line of the error
[2026-12-24 13:15:00] [START] [calendar_sync] Copies the calendars.
[2026-12-24 13:15:05] [ OK  ] [calendar_sync] Saved 12 entries
[2026-12-24 13:15:05] [ OK  ] [calendar_sync] Completed
[2026-12-25 11:15:00] [START] [watch_gold] Gold rate per gram.
[2026-12-25 11:15:02] [SKIP ] [watch_gold] No change
[2026-12-25 11:15:02] [ OK  ] [watch_gold] Completed
[2026-12-26 11:15:00] [START] [watch_gold] Gold rate per gram.
[2026-12-26 11:15:02] [FAIL ] [watch_gold] no gold rate found on any source
`

const badWeekText = `Kronos week, 20 Dec to 27 Dec
3 failed runs in 2 jobs

Gold rate: failed 1 time, last Sat 26 Dec 11:15, still failing
  no gold rate found on any source
Google Calendar sync: failed 2 times, last Thu 24 Dec 03:15, ok since
  token refresh failed`

const goodWeek = `[2026-12-26 03:55:00] [START] [notes_backup] Packs the vault.
[2026-12-26 03:55:09] [ OK  ] [notes_backup] Completed
`

const goodWeekText = `Kronos week, 20 Dec to 27 Dec
Jobs: no failures`

// digestCtx is a digest run at now ("2026-12-27 09:15") on the given log files.
func digestCtx(t *testing.T, now string, logs map[string]string, dry bool) (*job.Ctx, string, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte("paths: { vault: "+dir+", logs: logs, state: state.json, outbox: outbox, phone_inbox: phone }\n"+digestJobs), "test.yml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range logs {
		put(t, filepath.Join(dir, "logs", name), body)
	}
	j, _ := cfg.Job("weekly_digest")
	out := &bytes.Buffer{}
	c := job.NewCtx(context.Background(), cfg, j, dry, out)
	c.Now, err = time.ParseInLocation("2006-01-02 15:04", now, time.Local)
	if err != nil {
		t.Fatal(err)
	}
	return c, dir, out
}

// digestSent runs the digest and returns its one Telegram notice.
func digestSent(t *testing.T, c *job.Ctx, dir string) string {
	t.Helper()
	if err := weeklyDigest(c); err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "outbox", "*"))
	if len(files) != 1 {
		t.Fatalf("%d outbox files, want 1", len(files))
	}
	raw, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var m struct{ Kind, Text string }
	if err := json.Unmarshal(raw, &m); err != nil || m.Kind != "notice" {
		t.Fatalf("outbox %s: %v", raw, err)
	}
	if cards, _ := filepath.Glob(filepath.Join(dir, "phone", "*")); len(cards) != 0 {
		t.Errorf("phone cards: %v", cards)
	}
	return m.Text
}

// decemberDigest is the notice sent on Sunday 27 December for this log.
func decemberDigest(t *testing.T, log string) string {
	t.Helper()
	c, dir, _ := digestCtx(t, "2026-12-27 09:15", map[string]string{"kronos_202612.log": log + ownStart}, false)
	return digestSent(t, c, dir)
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("got:\n%s\n\nwant:\n%s", got, want)
	}
}

func TestDigestMessages(t *testing.T) {
	for _, tc := range []struct{ name, log, want string }{
		{"with failures", badWeek, badWeekText},
		{"without failures", goodWeek, goodWeekText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decemberDigest(t, tc.log)
			t.Logf("sent:\n%s", got)
			same(t, got, tc.want)
		})
	}
}

// The week from 27 December to 3 January is in two files; one run even crosses midnight.
func TestDigestCrossesMonthEnd(t *testing.T) {
	c, dir, _ := digestCtx(t, "2027-01-03 09:15", map[string]string{
		"kronos_202612.log": badWeek + `[2026-12-30 11:15:00] [START] [watch_gold] Gold rate per gram.
[2026-12-30 11:15:02] [FAIL ] [watch_gold] page not found
[2026-12-31 23:59:58] [START] [notes_backup] Packs the vault. (manual)
`,
		"kronos_202701.log": `[2027-01-01 00:00:07] [FAIL ] [notes_backup] disk full
[2027-01-02 11:15:00] [START] [watch_gold] Gold rate per gram.
[2027-01-02 11:15:02] [ OK  ] [watch_gold] Completed
`,
	}, false)
	same(t, digestSent(t, c, dir), `Kronos week, 27 Dec to 3 Jan
2 failed runs in 2 jobs

Notes backup: failed 1 time, last Thu 31 Dec 23:59, still failing
  disk full
Gold rate: failed 1 time, last Wed 30 Dec 11:15, ok since
  page not found`)
}

// Several errors in one run are one failed run, shown with the last one.
func TestDigestCountsRunOnce(t *testing.T) {
	same(t, decemberDigest(t, `[2026-12-21 11:15:00] [START] [watch_gold] Gold rate per gram.
[2026-12-21 11:15:01] [FAIL ] [watch_gold] first source failed
[2026-12-21 11:15:02] [WARN ] [watch_gold] second source is slow
[2026-12-21 11:15:03] [FAIL ] [watch_gold] all sources failed
`), `Kronos week, 20 Dec to 27 Dec
1 failed run in 1 job

Gold rate: failed 1 time, last Mon 21 Dec 11:15, still failing
  all sources failed`)
}

// Lines that are no failed run: an error in a run that ended well, a load error, a skipped slot, a run cut off by a restart.
func TestDigestIgnoresOtherLines(t *testing.T) {
	same(t, decemberDigest(t, goodWeek+`[2026-12-26 04:00:00] [FAIL ] [notes_backup] invalid schedule "x" – job skipped
[2026-12-26 04:00:00] [FAIL ] [natlas] runs.md does not parse
[2026-12-26 11:15:00] [START] [watch_gold] Gold rate per gram.
[2026-12-26 11:15:01] [FAIL ] [watch_gold] one source failed
[2026-12-26 11:15:02] [ OK  ] [watch_gold] Completed
[2026-12-26 11:20:00] [SKIP ] [watch_gold] Another job is running – this slot skipped
[2026-12-26 13:15:00] [START] [calendar_sync] Copies the calendars.
`), goodWeekText)
}

// A failure from before the 7 days is ignored, also when the job has not run since.
func TestDigestIgnoresOldFailures(t *testing.T) {
	same(t, decemberDigest(t, `[2026-12-20 09:14:59] [START] [watch_gold] Gold rate per gram.
[2026-12-20 09:15:02] [FAIL ] [watch_gold] old error
`+goodWeek), goodWeekText)
}

// Removed jobs are named in the log only.
func TestDigestLeavesOutRemovedJobs(t *testing.T) {
	removed := `[2026-12-21 04:00:00] [START] [old_pulse] Gone.
[2026-12-21 04:00:01] [FAIL ] [old_pulse] pulse broke
[2026-12-21 05:00:00] [START] [old_maps] Gone.
[2026-12-21 05:00:01] [ OK  ] [old_maps] Completed
`
	c, dir, out := digestCtx(t, "2026-12-27 09:15", map[string]string{"kronos_202612.log": removed + goodWeek}, false)
	same(t, digestSent(t, c, dir), goodWeekText)
	if !strings.Contains(out.String(), "[weekly_digest] Left out, no longer in kronos.yml: old_maps, old_pulse\n") {
		t.Errorf("log: %s", out)
	}

	// Runs of removed jobs alone say nothing about today's jobs.
	c, _, _ = digestCtx(t, "2026-12-27 09:15", map[string]string{"kronos_202612.log": removed}, false)
	if err := weeklyDigest(c); err == nil {
		t.Error("a week with only removed jobs should fail")
	}
}

func TestDigestShortensAndHides(t *testing.T) {
	failing := func(msg string) string {
		return "[2026-12-26 11:15:00] [START] [watch_gold] Gold.\n[2026-12-26 11:15:02] [FAIL ] [watch_gold] " + msg + "\n"
	}
	last := func(text string) string { return text[strings.LastIndex(text, "\n")+1:] }

	same(t, last(decemberDigest(t, failing(strings.Repeat("é", 200)))), "  "+strings.Repeat("é", 120))
	same(t, last(decemberDigest(t, failing("login failed: password=hunter2 for the page"))), "  login failed: password=«redacted» for the page")

	// A secret across the cut is hidden whole, not shown in part.
	secret := "abc1" + strings.Repeat("defg", 10)
	if got := decemberDigest(t, failing(strings.Repeat("x ", 50)+secret)); strings.Contains(got, "abc1") {
		t.Errorf("part of a secret is shown: %s", got)
	}
}

// Missing data fails the job; it is never "no failures".
func TestDigestFailsWithoutData(t *testing.T) {
	old := "[2026-12-01 03:55:00] [START] [notes_backup] Packs.\n[2026-12-01 03:55:09] [ OK  ] [notes_backup] Completed\n"
	for name, tc := range map[string]struct {
		now  string
		logs map[string]string
		want string
	}{
		"no log":               {"2026-12-27 09:15", nil, "Cannot read"},
		"no log of last month": {"2027-01-03 09:15", map[string]string{"kronos_202701.log": strings.ReplaceAll(goodWeek, "2026-12-26", "2027-01-02")}, "Cannot read"},
		"no runs in the week":  {"2026-12-27 09:15", map[string]string{"kronos_202612.log": old + ownStart}, "no job runs from 20 Dec to 27 Dec"},
		"empty log":            {"2026-12-27 09:15", map[string]string{"kronos_202612.log": ""}, "no job runs"},
	} {
		c, dir, _ := digestCtx(t, tc.now, tc.logs, false)
		if err := weeklyDigest(c); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error %v, want %q", name, err, tc.want)
		}
		if files, _ := filepath.Glob(filepath.Join(dir, "outbox", "*")); len(files) != 0 {
			t.Errorf("%s: a message was sent", name)
		}
	}

	// A log that exists but cannot be read (a folder: also unreadable for root, unlike mode 000).
	c, dir, _ := digestCtx(t, "2026-12-27 09:15", nil, false)
	if err := os.Mkdir(filepath.Join(dir, "logs", "kronos_202612.log"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := weeklyDigest(c); err == nil || !strings.Contains(err.Error(), "Cannot read") {
		t.Errorf("unreadable log: %v", err)
	}
}

// Syncthing conflict copies of a log are not read.
func TestDigestIgnoresConflictCopies(t *testing.T) {
	c, dir, _ := digestCtx(t, "2026-12-27 09:15", map[string]string{
		"kronos_202612.log": goodWeek,
		"kronos_202612.sync-conflict-20261224-120000-ABCDEFG.log": badWeek,
	}, false)
	same(t, digestSent(t, c, dir), goodWeekText)
}

// A dry run prints the message, sends nothing and writes no file.
func TestDigestDryRun(t *testing.T) {
	c, dir, out := digestCtx(t, "2026-12-27 09:15", map[string]string{"kronos_202612.log": badWeek}, true)
	if err := weeklyDigest(c); err != nil {
		t.Fatal(err)
	}
	if want := "    " + strings.ReplaceAll(badWeekText, "\n", "\n    ") + "\n"; !strings.Contains(out.String(), want) {
		t.Errorf("printed:\n%s\nwant:\n%s", out, want)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*", "*"))
	if len(files) != 1 {
		t.Errorf("files after a dry run: %v", files)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "logs", "kronos_202612.log"))
	if err != nil || string(raw) != badWeek {
		t.Errorf("the log changed: %v", err)
	}
}

// finishedRuns passes on when the scheduler is ready and when a run ends.
type finishedRuns struct{ ready, done chan struct{} }

func (f finishedRuns) Ready()                     { close(f.ready) }
func (f finishedRuns) JobStarted(scheduler.Info)  {}
func (f finishedRuns) JobFinished(scheduler.Info) { f.done <- struct{}{} }

// Logs written by the real scheduler: a failed run from Natlas counts, a failed dry run does not.
func TestDigestReadsSchedulerLogs(t *testing.T) {
	now := time.Now()
	c, dir, _ := digestCtx(t, now.Format("2006-01-02 15:04"), map[string]string{
		"kronos_" + now.AddDate(0, 0, -7).Format("200601") + ".log": "", // early in a month, last month's log is read too
	}, false)
	s := scheduler.New(c.Cfg, &bytes.Buffer{})
	hooks := finishedRuns{make(chan struct{}), make(chan struct{})}
	s.SetHooks(hooks)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { defer close(stopped); s.Run(ctx) }()
	<-hooks.ready
	for _, dry := range []bool{true, false, true} {
		if err := s.Submit("broken", dry, "ticket"); err != nil {
			t.Error(err)
			break
		}
		<-hooks.done
	}
	cancel()
	<-stopped

	c.Now = time.Now()
	got := digestSent(t, c, dir)
	if !strings.Contains(got, "\n1 failed run in 1 job\n\nBroken script: failed 1 time, last ") ||
		!strings.HasSuffix(got, ", still failing\n  Exited with code 3") {
		t.Errorf("digest:\n%s", got)
	}
}
