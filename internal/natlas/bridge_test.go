package natlas

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/scheduler"
	"gitlab.com/niharokz/kronos/internal/store"
)

// fakeRun stands in for the scheduler.
type fakeRun struct {
	busy      map[string]bool
	submitted []string
	err       error
}

func (f *fakeRun) Submit(name string, dry bool, ticket string) error {
	if f.err != nil {
		return f.err
	}
	if f.busy[name] {
		return scheduler.ErrBusy
	}
	f.busy[name] = true
	f.submitted = append(f.submitted, ticket)
	return nil
}
func (f *fakeRun) Busy(name string) bool { return f.busy[name] }
func (f *fakeRun) NextRun(name string) time.Time {
	return time.Date(2026, 12, 25, 3, 15, 0, 0, time.Local)
}
func (f *fakeRun) Scheduled(name string) bool { return name != "off_job" && name != "disabled_job" }

const testJobs = `
natlas: { enabled: true, keep_runs: 50 }
jobs:
  restarted: { schedule: "@startup", group: start, natlas: "off" }
  calendar_sync: { schedule: "15 3 * * *", title: Google Calendar sync, group: nightly, description: "Copies calendars." }
  event_update: { schedule: "55 2 * * *", group: nightly, natlas: dry }
  archive_rollover: { schedule: "45 3 1 1 *", group: nightly, natlas: "off" }
  watch_gold: { schedule: "15 11 * * *", group: monitors }
  disabled_job: { schedule: "0 1 * * *", enabled: false }
`

// testBridge: a vault in a temp dir, the bridge at 18:41 on 24 Dec 2026.
func testBridge(t *testing.T, extra string) (*Bridge, *fakeRun, string, *bytes.Buffer) {
	t.Helper()
	vault := t.TempDir()
	cfg, err := config.Parse([]byte("paths: { vault: "+vault+" }\n"+testJobs+extra), "test.yml")
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	run := &fakeRun{busy: map[string]bool{}}
	b := New(cfg, run, "1.2.6", job.NewLogger("natlas", "", out))
	b.now = func() time.Time { return time.Date(2026, 12, 24, 18, 41, 30, 0, time.Local) }
	return b, run, vault, out
}

func runsFile(vault string) string { return filepath.Join(vault, "data", "kronos", "runs.md") }

// addRequest appends a record the way Natlas does (id first, fields in schema order).
func addRequest(t *testing.T, vault, rec string) {
	t.Helper()
	path := runsFile(vault)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(raw), "runs: []\n", "runs:\n", 1)
	if err := os.WriteFile(path, []byte(s+rec), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond) // distinct mtime
}

func req(id, job, dry, requested string) string {
	return "  - id: " + id + "\n    job: " + job + "\n    dry_run: " + dry + "\n    requested: '" + requested + "'\n    source: natlas\n    status: queued\n"
}

// record returns the runs.md record with this id.
func record(t *testing.T, vault, id string) map[string]string {
	t.Helper()
	recs, err := store.LoadRecords(runsFile(vault), "runs", true)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if store.Field(r, "id") == id {
			m := map[string]string{}
			for i := 0; i+1 < len(r.Content); i += 2 {
				m[r.Content[i].Value] = r.Content[i+1].Value
			}
			return m
		}
	}
	t.Fatalf("record %s not in runs.md", id)
	return nil
}

// Ready writes jobs.md (contract fields, in order) and an empty runs.md.
func TestReadyWritesBothFiles(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.Ready()
	recs, err := store.LoadRecords(filepath.Join(vault, "data", "kronos", "jobs.md"), "jobs", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 6 {
		t.Fatalf("jobs: %d", len(recs))
	}
	var keys []string
	for i := 0; i < len(recs[1].Content); i += 2 {
		keys = append(keys, recs[1].Content[i].Value)
	}
	if strings.Join(keys, ",") != strings.Join(JobFields, ",") {
		t.Errorf("fields: %v", keys)
	}
	want := map[string]map[string]string{
		"restarted":     {"natlas_run": "false", "natlas_mode": "off", "schedule": "at start"},
		"calendar_sync": {"natlas_run": "true", "natlas_mode": "run", "schedule": "daily 03:15", "title": "Google Calendar sync", "last_status": "never", "next_run": "2026-12-25 03:15:00"},
		"event_update":  {"natlas_run": "true", "natlas_mode": "dry"},
		"disabled_job":  {"enabled": "false", "natlas_run": "false", "natlas_mode": "off"},
	}
	for _, r := range recs {
		for k, v := range want[store.Field(r, "id")] {
			if got := store.Field(r, k); got != v {
				t.Errorf("%s.%s = %q, want %q", store.Field(r, "id"), k, got, v)
			}
		}
	}
	if raw, _ := os.ReadFile(runsFile(vault)); !strings.Contains(string(raw), "runs: []") || !strings.HasPrefix(string(raw), "# Kronos run requests") {
		t.Errorf("runs.md:\n%s", raw)
	}
}

// A request goes queued → submitted → running → done; Kronos fills in its fields, redacts the log,
// and keeps the file's other keys, comments and records.
func TestContractRoundTrip(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	b.Ready()
	addRequest(t, vault, req("calendar_sync-20261224-184110", "calendar_sync", "false", "2026-12-24 18:41:10")+
		"  # a comment Natlas kept\n  - id: old-one\n    job: watch_gold\n    status: done\n    x_extra: keep me\n")
	raw, _ := os.ReadFile(runsFile(vault))
	os.WriteFile(runsFile(vault), []byte("natlas_view: { sort: newest }\n"+string(raw)), 0o644)
	b.process(b.now())
	if len(run.submitted) != 1 || run.submitted[0] != "calendar_sync-20261224-184110@2026-12-24 18:41:10" {
		t.Fatalf("submitted %v", run.submitted)
	}
	start := b.now()
	b.JobStarted(scheduler.Info{Job: "calendar_sync", Ticket: "calendar_sync-20261224-184110@2026-12-24 18:41:10", Started: start})
	if r := record(t, vault, "calendar_sync-20261224-184110"); r["status"] != RunRunning || r["started"] != "2026-12-24 18:41:30" {
		t.Errorf("running: %v", r)
	}
	b.JobFinished(scheduler.Info{Job: "calendar_sync", Ticket: "calendar_sync-20261224-184110@2026-12-24 18:41:10", Started: start, Duration: 1600 * time.Millisecond,
		Status: "ok", Summary: "calendar.md: 214 events", Tail: []string{"[x] [ OK  ] [calendar_sync] refreshed access_token=ya29.abcdefghijklmnop"}})
	r := record(t, vault, "calendar_sync-20261224-184110")
	if r["status"] != RunDone || r["duration_s"] != "1.6" || r["summary"] != "calendar.md: 214 events" || r["finished"] == "" {
		t.Errorf("done: %v", r)
	}
	if strings.Contains(r["log_tail"], "ya29") || !strings.Contains(r["log_tail"], "«redacted»") {
		t.Errorf("log not redacted: %q", r["log_tail"])
	}
	if o := record(t, vault, "old-one"); o["x_extra"] != "keep me" || o["status"] != "done" {
		t.Errorf("other record changed: %v", o)
	}
	text, _ := os.ReadFile(runsFile(vault))
	if !strings.Contains(string(text), "natlas_view:") || !strings.Contains(string(text), "a comment Natlas kept") {
		t.Errorf("unknown key or comment lost:\n%s", text)
	}
	jobs, _ := os.ReadFile(filepath.Join(vault, "data", "kronos", "jobs.md"))
	if !strings.Contains(string(jobs), "last_status: ok") || strings.Contains(string(jobs), "ya29") {
		t.Errorf("jobs.md:\n%s", jobs)
	}
}

// Every refusal rule sets refused (or expired) with a plain reason, and nothing is submitted.
func TestRefusals(t *testing.T) {
	cases := []struct{ name, rec, status, note string }{
		{"unknown job", req("a", "nope", "false", "2026-12-24 18:40:00"), RunRefused, "unknown job"},
		{"off", req("a", "archive_rollover", "false", "2026-12-24 18:40:00"), RunRefused, "may not start"},
		{"dry only", req("a", "event_update", "false", "2026-12-24 18:40:00"), RunRefused, "only a dry run"},
		{"startup", req("a", "restarted", "true", "2026-12-24 18:40:00"), RunRefused, "runs at start"},
		{"disabled", req("a", "disabled_job", "false", "2026-12-24 18:40:00"), RunRefused, "switched off"},
		{"expired", req("a", "calendar_sync", "false", "2026-12-24 18:20:00"), RunExpired, "ask again"},
		{"bad time", req("a", "calendar_sync", "false", "soon"), RunRefused, "requested is missing"},
		{"bad dry_run", strings.Replace(req("a", "calendar_sync", "false", "2026-12-24 18:40:00"), "dry_run: false", "dry_run: 'yes'", 1), RunRefused, "true or false"},
		{"argument", req("a", "calendar_sync", "false", "2026-12-24 18:40:00") + "    args: --all\n", RunRefused, "only dry_run"},
		{"kronos field", req("a", "calendar_sync", "false", "2026-12-24 18:40:00") + "    summary: fake\n", RunRefused, "written by Kronos"},
		{"source", strings.Replace(req("a", "calendar_sync", "false", "2026-12-24 18:40:00"), "source: natlas", "source: telegram", 1), RunRefused, "source must be natlas"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, run, vault, _ := testBridge(t, "")
			b.Ready()
			addRequest(t, vault, c.rec)
			b.process(b.now())
			r := record(t, vault, "a")
			if r["status"] != c.status || !strings.Contains(r["note"], c.note) {
				t.Errorf("got %s %q, want %s %q", r["status"], r["note"], c.status, c.note)
			}
			if len(run.submitted) != 0 {
				t.Errorf("submitted %v", run.submitted)
			}
		})
	}
}

// A job already running, a second request for the same job, and too many waiting are refused;
// null fields that Natlas writes for the result columns are fine.
func TestBusyAndQueueLimits(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	b.cfg.Natlas.MaxQueued = 1
	b.Ready()
	run.busy["watch_gold"] = true
	addRequest(t, vault, req("busy", "watch_gold", "false", "2026-12-24 18:40:00")+
		req("first", "calendar_sync", "false", "2026-12-24 18:40:00")+"    note:\n    summary: ''\n"+
		req("same", "calendar_sync", "true", "2026-12-24 18:40:01")+
		req("full", "event_update", "true", "2026-12-24 18:40:02"))
	b.process(b.now())
	for id, want := range map[string]string{"busy": "already running", "first": "", "same": "already running", "full": "already waiting"} {
		r := record(t, vault, id)
		if want == "" {
			if r["status"] != RunQueued {
				t.Errorf("%s: %v", id, r)
			}
			continue
		}
		if r["status"] != RunRefused || !strings.Contains(r["note"], want) {
			t.Errorf("%s: %s %q, want %q", id, r["status"], r["note"], want)
		}
	}
}

// Inside natlas.hold a request waits with a note, and runs once the window ends.
func TestNightlyHold(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	night := time.Date(2026, 12, 24, 2, 30, 0, 0, time.Local)
	b.now = func() time.Time { return night }
	b.Ready()
	addRequest(t, vault, req("n", "calendar_sync", "false", "2026-12-24 02:29:00"))
	b.process(night)
	if r := record(t, vault, "n"); r["status"] != RunQueued || !strings.Contains(r["note"], "until 04:05") || len(run.submitted) != 0 {
		t.Fatalf("held: %v %v", r, run.submitted)
	}
	later := time.Date(2026, 12, 24, 4, 6, 0, 0, time.Local) // more than 15 min later: still not expired
	b.process(later)
	if r := record(t, vault, "n"); len(run.submitted) != 1 || r["note"] != "" {
		t.Errorf("after hold: %v %v", r, run.submitted)
	}
}

// A runs.md that does not parse is left byte for byte, one alert goes out, and work resumes once fixed.
func TestParseFailureNeverWipes(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.Ready()
	broken := "runs:\n  - id: x\n    job: [unclosed\n"
	os.WriteFile(runsFile(vault), []byte(broken), 0o644)
	b.process(b.now())
	b.process(b.now())
	if raw, _ := os.ReadFile(runsFile(vault)); string(raw) != broken {
		t.Fatalf("runs.md changed:\n%s", raw)
	}
	alerts, _ := filepath.Glob(filepath.Join(vault, "data", "outbox", "*-alert.json"))
	if len(alerts) != 1 {
		t.Errorf("alerts: %d, want 1", len(alerts))
	}
	os.WriteFile(runsFile(vault), []byte("runs:\n"+req("ok", "calendar_sync", "false", "2026-12-24 18:41:00")), 0o644)
	b.process(b.now())
	if r := record(t, vault, "ok"); r["status"] != RunQueued || b.parseAlerted {
		t.Errorf("after fix: %v", r)
	}
}

// If a Natlas write overwrites Kronos's result with its stale copy, Kronos puts the result back
// and does not run the request again.
func TestResultReappliedAfterOverwrite(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	b.Ready()
	addRequest(t, vault, req("r1", "calendar_sync", "false", "2026-12-24 18:41:00"))
	stale, _ := os.ReadFile(runsFile(vault))
	b.process(b.now())
	b.JobStarted(scheduler.Info{Job: "calendar_sync", Ticket: "r1@2026-12-24 18:41:00", Started: b.now()})
	run.busy["calendar_sync"] = false
	b.JobFinished(scheduler.Info{Job: "calendar_sync", Ticket: "r1@2026-12-24 18:41:00", Started: b.now(), Status: "ok", Summary: "done"})
	os.WriteFile(runsFile(vault), stale, 0o644)
	time.Sleep(5 * time.Millisecond)
	b.process(b.now())
	if r := record(t, vault, "r1"); r["status"] != RunDone || len(run.submitted) != 1 {
		t.Errorf("after overwrite: %v, submitted %v", r, run.submitted)
	}
}

// runs.md keeps keep_runs records; the oldest finished ones move to logs/kronos/runs_YYYYMM.md.
func TestTrimToMonthlyLog(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.cfg.Natlas.KeepRuns = 3
	b.Ready()
	var recs string
	for i, s := range []string{"10", "11", "12", "13", "14"} {
		recs += "  - id: old" + s + "\n    job: watch_gold\n    requested: '2026-12-24 " + s + ":00:00'\n    status: done\n"
		_ = i
	}
	addRequest(t, vault, recs+req("live", "calendar_sync", "false", "2026-12-24 18:41:00"))
	b.process(b.now())
	all, _ := store.LoadRecords(runsFile(vault), "runs", true)
	var ids []string
	for _, r := range all {
		ids = append(ids, store.Field(r, "id"))
	}
	if strings.Join(ids, ",") != "old13,old14,live" {
		t.Errorf("kept %v", ids)
	}
	hist, err := store.LoadRecords(filepath.Join(vault, "logs", "kronos", "runs_202612.md"), "x", false)
	_ = hist
	raw, _ := os.ReadFile(filepath.Join(vault, "logs", "kronos", "runs_202612.md"))
	if err != nil && !strings.Contains(string(raw), "old10") || !strings.Contains(string(raw), "old12") || strings.Contains(string(raw), "old13") {
		t.Errorf("history:\n%s", raw)
	}
}

// A request only in a Syncthing conflict copy is merged in; the copy is removed.
func TestConflictCopyMerged(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	b.Ready()
	cp := filepath.Join(vault, "data", "kronos", "runs.sync-conflict-20261224-184000-ABCDEFG.md")
	os.WriteFile(cp, []byte("runs:\n"+req("phone", "watch_gold", "false", "2026-12-24 18:40:00")), 0o644)
	b.process(b.now())
	if r := record(t, vault, "phone"); r["status"] != RunQueued || len(run.submitted) != 1 {
		t.Errorf("merged: %v %v", r, run.submitted)
	}
	if _, err := os.Stat(cp); !errors.Is(err, os.ErrNotExist) {
		t.Error("conflict copy not removed")
	}
}

// Natlas 1.0.4 writes ids from the job (calendar-sync, calendar-sync-2 …), an ISO time with offset and
// every other field empty; an id that comes back for a new request is a new request.
func TestNatlasRequestShape(t *testing.T) {
	b, run, vault, _ := testBridge(t, "")
	b.Ready()
	iso := b.now().Add(-time.Minute).Format(time.RFC3339)
	natlas := func(id, dry string) string {
		return "  - id: " + id + "\n    job: calendar_sync\n    dry_run: " + dry + "\n    status: queued\n    source: natlas\n" +
			"    requested: '" + iso + "'\n    note: null\n    started: null\n    finished: null\n    duration_s: null\n    summary: null\n    log_tail: null\n"
	}
	addRequest(t, vault, natlas("calendar-sync", "true"))
	b.process(b.now())
	if r := record(t, vault, "calendar-sync"); r["status"] != RunQueued || len(run.submitted) != 1 {
		t.Fatalf("natlas request: %v %v", r, run.submitted)
	}
	run.busy["calendar_sync"] = false
	b.JobFinished(scheduler.Info{Job: "calendar_sync", Ticket: run.submitted[0], DryRun: true, Started: b.now(), Status: "ok", Summary: "dry"})
	if r := record(t, vault, "calendar-sync"); r["status"] != RunDone {
		t.Fatalf("done: %v", r)
	}
	// the old record is removed in Natlas and the same id comes back for a new request
	raw, _ := os.ReadFile(filepath.Join(vault, "data", "kronos", "runs.md"))
	os.WriteFile(filepath.Join(vault, "data", "kronos", "runs.md"), []byte(strings.SplitN(string(raw), "runs:", 2)[0]+"runs: []\n"), 0o644)
	iso = b.now().Format(time.RFC3339)
	addRequest(t, vault, natlas("calendar-sync", "false"))
	b.process(b.now())
	if r := record(t, vault, "calendar-sync"); r["status"] != RunQueued || len(run.submitted) != 2 {
		t.Fatalf("reused id: %v %v", r, run.submitted)
	}
}

// After a restart a request that was running is marked failed; a queued one is handed over again.
func TestRestartRecovery(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.Ready()
	addRequest(t, vault, req("cut", "calendar_sync", "false", "2026-12-24 18:41:00")+req("wait", "watch_gold", "false", "2026-12-24 18:41:00"))
	b.process(b.now())
	b.JobStarted(scheduler.Info{Job: "calendar_sync", Ticket: "cut@2026-12-24 18:41:00", Started: b.now()})

	b2 := New(b.cfg, &fakeRun{busy: map[string]bool{}}, "1.2.6", b.log)
	b2.now = b.now
	b2.Ready()
	if r := record(t, vault, "cut"); r["status"] != RunFailed || !strings.Contains(r["note"], "restarted") {
		t.Errorf("cut: %v", r)
	}
	if run2 := b2.run.(*fakeRun); len(run2.submitted) != 1 || run2.submitted[0] != "wait@2026-12-24 18:41:00" {
		t.Errorf("resubmitted %v", run2.submitted)
	}
}

// jobs.md is rewritten only when something besides the time changes.
func TestJobsWrittenOnlyOnChange(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.Ready()
	path := filepath.Join(vault, "data", "kronos", "jobs.md")
	before, _ := os.Stat(path)
	time.Sleep(10 * time.Millisecond)
	b.now = func() time.Time { return time.Date(2026, 12, 24, 19, 0, 0, 0, time.Local) }
	b.writeJobs(b.now(), false)
	if after, _ := os.Stat(path); !after.ModTime().Equal(before.ModTime()) {
		t.Error("rewritten without a change")
	}
	b.JobStarted(scheduler.Info{Job: "watch_gold", Started: b.now()})
	if raw, _ := os.ReadFile(path); !strings.Contains(string(raw), "last_status: running") {
		t.Errorf("not marked running:\n%s", raw)
	}
}

// Human schedule wording.
func TestHuman(t *testing.T) {
	for in, want := range map[string]string{
		"55 3 * * *": "daily 03:55", "40 9,15,21 * * *": "daily 09:40, 15:40, 21:40", "10 * * * *": "hourly at :10",
		"17,47 * * * *": "hourly at :17 and :47", "*/30 8-22 * * *": "every 30 min, 08:00–22:59", "45 3 1 1 *": "1 Jan 03:45",
		"@startup": "at start", "@manual": "on request", "0 4 * * 1": "Mon 04:00", "0 4 * * 1-5": "Mon–Fri 04:00",
		"35 11 * * 1": "Mon 11:35", "15 3,13 * * *": "daily 03:15, 13:15", "20 5-23 * * *": "hourly at :20, 05:20–23:20",
		"0 9 * * 1,4": "Mon, Thu 09:00", "0 9 * * 1-5": "Mon–Fri 09:00", "0 9 * * 0": "Sun 09:00", "0 9 * * 7": "Sun 09:00",
		"0 9 * * 6,7": "Sat, Sun 09:00", "0 9 * * 5-7": "Fri–Sun 09:00",
		// other shapes stay as written
		"0 9 1 * 1": "0 9 1 * 1", "0 9,15 * * 1-5": "0 9,15 * * 1-5", "0 9 * * 1-3,5": "0 9 * * 1-3,5", "0 9 * * 5-1": "0 9 * * 5-1",
		"0 9 * * 8": "0 9 * * 8", "0 9 * * mon": "0 9 * * mon", "0 9 * * */2": "0 9 * * */2", "0 */6 * * *": "0 */6 * * *",
	} {
		if got := humanSchedule(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
	if got := Human(config.Job{Schedule: "20 * * * *", RunAtStart: true, Watch: []string{"x"}}); got != "hourly at :20, at start, on change" {
		t.Errorf("Human: %q", got)
	}
}

// Secrets never reach the files.
func TestRedact(t *testing.T) {
	for in, gone := range map[string]string{
		"refresh_token: 1//0gAbCdEf":                     "1//0gAbCdEf",
		`{"client_secret":"s3cr3t"}`:                     "s3cr3t",
		"Authorization: Bearer abc.def.ghi":              "abc.def.ghi",
		"GET https://x.y/z?key=SECRET123&a=1":            "SECRET123",
		"token 4f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a": "4f9a8b7c6d5e4f3a2b1c0d9e8f7a6b5c4d3e2f1a",
	} {
		if out := Redact(in); strings.Contains(out, gone) || !strings.Contains(out, "«redacted»") {
			t.Errorf("%q → %q", in, out)
		}
	}
	if s := "Wrote notes_20261224_035500.tar.gz: 1200 files, 64.9 MB"; Redact(s) != s {
		t.Errorf("redacted a normal line: %q", Redact(s))
	}
}

// Ready writes the shipped plugin.yml next to jobs.md (natlas.plugin), and leaves an equal one alone.
func TestPluginWritten(t *testing.T) {
	b, _, vault, _ := testBridge(t, "")
	b.Plugin = []byte("title: Kronos\n")
	b.Ready()
	path := filepath.Join(vault, "data", "kronos", "plugin.yml")
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "title: Kronos\n" {
		t.Fatalf("plugin.yml: %q %v", raw, err)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(path, old, old)
	b.writePlugin()
	if info, _ := os.Stat(path); !info.ModTime().Equal(old) {
		t.Error("an equal plugin.yml was rewritten")
	}
	b.cfg.Natlas.Plugin = false
	os.Remove(path)
	b.writePlugin()
	if _, err := os.Stat(path); err == nil {
		t.Error("natlas.plugin: false still wrote plugin.yml")
	}
}
