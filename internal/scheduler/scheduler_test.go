package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/state"
)

func init() {
	job.Register("test_ok", func(c *job.Ctx) error { c.Log.OK("fine"); return nil })
	job.Register("test_fail", func(c *job.Ctx) error { return errors.New("something broke") })
	job.Register("test_panic", func(c *job.Ctx) error { panic("boom") })
	job.Register("test_slow", func(c *job.Ctx) error { time.Sleep(3 * time.Second); return nil })
	job.Register("test_block", func(c *job.Ctx) error { <-release; return nil })
}

// release lets one test_block run end.
var release = make(chan struct{})

func testConfig(t *testing.T, jobs string) (*config.Config, string) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte("paths:\n  logs: "+dir+"/logs\n  state: "+dir+"/state.json\n  outbox: "+dir+"/outbox\n  events: "+dir+"/event.md\njobs:\n"+jobs), dir+"/kronos.yml")
	if err != nil {
		t.Fatal(err)
	}
	return cfg, dir
}

func outboxMessages(t *testing.T, dir string) []map[string]any {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "outbox", "*.json"))
	var msgs []map[string]any
	for _, f := range files {
		raw, _ := os.ReadFile(f)
		var m map[string]any
		json.Unmarshal(raw, &m)
		msgs = append(msgs, m)
	}
	return msgs
}

func TestExecuteOutcomes(t *testing.T) {
	cfg, _ := testConfig(t, "  test_slow: {schedule: '@manual', timeout: 1}\n")
	var out bytes.Buffer
	if err := Execute(cfg, config.Job{Name: "test_ok"}, false, &out); err != nil {
		t.Errorf("ok job: %v", err)
	}
	if err := Execute(cfg, config.Job{Name: "test_fail"}, false, &out); err == nil || err.Error() != "something broke" {
		t.Errorf("fail job: %v", err)
	}
	if err := Execute(cfg, config.Job{Name: "test_panic"}, false, &out); err == nil || !strings.Contains(err.Error(), "crashed: boom") {
		t.Errorf("panic job: %v", err)
	}
	slow, _ := cfg.Job("test_slow")
	start := time.Now()
	if err := Execute(cfg, slow, false, &out); err == nil || !strings.Contains(err.Error(), "Timed out after 1s") {
		t.Errorf("slow job: %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("timeout did not return promptly")
	}
	if err := Execute(cfg, config.Job{Name: "nope"}, false, &out); err == nil {
		t.Error("unregistered job should fail")
	}
}

func TestCommandJob(t *testing.T) {
	cfg, dir := testConfig(t, `  script_ok:
    schedule: '@manual'
    command: ["sh", "-c", "echo $KRONOS_JOB $KRONOS_DRY_RUN > $KRONOS_LOGS.out"]
  script_fail:
    schedule: '@manual'
    command: ["sh", "-c", "echo line1 >&2; echo disk full >&2; exit 3"]
  script_slow:
    schedule: '@manual'
    timeout: 1
    command: ["sleep", "5"]
`)
	var out bytes.Buffer
	ok, _ := cfg.Job("script_ok")
	if err := Execute(cfg, ok, false, &out); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(dir + "/logs.out"); strings.TrimSpace(string(raw)) != "script_ok 0" {
		t.Errorf("env not passed: %q", raw)
	}
	bad, _ := cfg.Job("script_fail")
	if err := Execute(cfg, bad, false, &out); err == nil || err.Error() != "Exited with code 3\nline1\ndisk full" {
		t.Errorf("failing script: %v", err)
	}
	slow, _ := cfg.Job("script_slow")
	if err := Execute(cfg, slow, false, &out); err == nil || !strings.Contains(err.Error(), "Timed out after 1s – killed") {
		t.Errorf("slow script: %v", err)
	}
}

func TestBadJobsAreSkippedAndAlerted(t *testing.T) {
	cfg, dir := testConfig(t, `  good: {schedule: '@manual', command: [true]}
  badcron: {schedule: '61 * * * *', command: [true]}
  ghost: {schedule: '0 2 * * *'}
  off: {schedule: '0 2 * * *', enabled: false}
`)
	s := New(cfg, &bytes.Buffer{})
	if len(s.tasks) != 1 || s.tasks[0].job.Name != "good" {
		t.Fatalf("tasks = %d", len(s.tasks))
	}
	titles := map[string]bool{}
	for _, m := range outboxMessages(t, dir) {
		if m["kind"] == "alert" {
			titles[m["title"].(string)] = true
		}
	}
	if !titles["badcron"] || !titles["ghost"] || titles["off"] {
		t.Errorf("alerts = %v", titles)
	}
}

func TestCatchUpRunsMissedSlotsInOrder(t *testing.T) {
	cfg, dir := testConfig(t, `  first: {schedule: '0 2 * * *', command: [true]}
  second: {schedule: '30 2 * * *', command: [true]}
  never_ran: {schedule: '0 3 * * *', command: [true]}
  opted_out: {schedule: '0 2 * * *', catch_up: false, command: [true]}
  fresh: {schedule: '0 2 * * *', command: [true]}
`)
	now := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	lastNight := time.Date(2026, 10, 4, 2, 0, 0, 0, time.Local)
	for _, name := range []string{"second", "first", "opted_out"} {
		state.Record(dir+"/state.json", name, lastNight, time.Second, nil)
	}
	state.Record(dir+"/state.json", "fresh", now.Add(-time.Hour), time.Second, nil) // already ran today

	s := New(cfg, &bytes.Buffer{})
	s.catchUp(now)
	var queued []string
	for len(s.queue) > 0 {
		r := <-s.queue
		queued = append(queued, r.t.job.Name+" ("+r.reason+")")
	}
	want := []string{"first (catch-up for 2026-10-05 02:00)", "second (catch-up for 2026-10-05 02:30)"}
	if strings.Join(queued, "|") != strings.Join(want, "|") {
		t.Errorf("queued = %v\nwant     %v", queued, want)
	}
}

func TestPrev(t *testing.T) {
	_, sched, _ := ParseSchedule("40 5 * * *")
	now := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	if got := Prev(sched, now, 48*time.Hour); !got.Equal(time.Date(2026, 10, 5, 5, 40, 0, 0, time.Local)) {
		t.Errorf("Prev = %v", got)
	}
	_, yearly, _ := ParseSchedule("30 3 1 1 *")
	if got := Prev(yearly, now, 48*time.Hour); !got.IsZero() {
		t.Errorf("yearly outside window = %v", got)
	}
}

func TestWatchTriggersAfterQuietPeriod(t *testing.T) {
	watched := filepath.Join(t.TempDir(), "watched.md")
	cfg, _ := testConfig(t, "  w: {schedule: '@manual', command: [true], watch: ["+watched+"]}\n")
	s := New(cfg, &bytes.Buffer{})
	w := s.tasks[0].watches[0]
	os.WriteFile(w.path, []byte("v1"), 0o644)
	t0 := time.Now()
	s.checkWatches(t0) // change seen
	if len(s.queue) != 0 {
		t.Fatal("fired before the quiet period")
	}
	s.checkWatches(t0.Add(5 * time.Second)) // still settling (tick is 10s)
	if len(s.queue) != 0 {
		t.Fatal("fired too early")
	}
	s.checkWatches(t0.Add(11 * time.Second))
	if len(s.queue) != 1 {
		t.Fatal("did not fire after the quiet period")
	}
	if r := <-s.queue; r.reason != "changed: watched.md" {
		t.Errorf("reason = %q", r.reason)
	}
}

// A change that arrives while another job runs waits for that job and starts right after it;
// so does a cron slot. Two jobs never run at the same time.
func TestChangeDuringAnotherJobRunsAfterIt(t *testing.T) {
	drafts := filepath.Join(t.TempDir(), "events.md")
	cfg, _ := testConfig(t, "  test_block: {schedule: '@manual'}\n  test_ok: {schedule: '17 * * * *', watch: ["+drafts+"]}\n  test_fail: {schedule: '58 3 * * *'}\n")
	s := New(cfg, io.Discard)
	rec := &recorder{ready: make(chan struct{}), started: make(chan Info, 8), finished: make(chan Info, 8)}
	s.SetHooks(rec)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go s.worker(ctx, done)
	t.Cleanup(func() { cancel(); <-done })

	s.enqueue(s.task("test_block"), "")
	<-rec.started
	os.WriteFile(drafts, []byte("v1"), 0o644)
	t0 := time.Now()
	s.checkWatches(t0)
	s.checkWatches(t0.Add(11 * time.Second)) // quiet: queued behind the running job
	s.mu.Lock()
	s.task("test_fail").next = t0
	s.mu.Unlock()
	s.enqueueDue(t0)
	if !s.Busy("test_ok") || !s.Busy("test_fail") || len(rec.started) != 0 {
		t.Fatalf("queued %v %v, started %d", s.Busy("test_ok"), s.Busy("test_fail"), len(rec.started))
	}
	release <- struct{}{}
	for _, want := range []string{"test_block", "test_ok", "test_fail"} {
		if f := <-rec.finished; f.Job != want {
			t.Errorf("finished %s, want %s", f.Job, want)
		}
	}
	if st := <-rec.started; st.Reason != "changed: events.md" {
		t.Errorf("reason %q", st.Reason)
	}
}

// A job that writes its own watched file is not started again by it.
func TestOwnWritesDoNotTrigger(t *testing.T) {
	file := filepath.Join(t.TempDir(), "own.md")
	cfg, _ := testConfig(t, "  own: {schedule: '@manual', watch: ["+file+"], command: [sh, -c, 'echo x >> "+file+"']}\n")
	s := New(cfg, io.Discard)
	rec := &recorder{ready: make(chan struct{}), started: make(chan Info, 8), finished: make(chan Info, 8)}
	s.SetHooks(rec)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go s.worker(ctx, done)
	t.Cleanup(func() { cancel(); <-done })
	s.enqueue(s.tasks[0], "")
	if f := <-rec.finished; f.Err != nil {
		t.Fatal(f.Err)
	}
	now := time.Now()
	s.checkWatches(now)
	s.checkWatches(now.Add(11 * time.Second))
	if s.Busy("own") || len(rec.started) != 1 {
		t.Error("started again by its own write")
	}
}

// A file that changes while its run waits in the queue puts the run off until it is quiet;
// a request from Natlas still runs at once.
func TestRunIsPutOffWhileFileChanges(t *testing.T) {
	drafts := filepath.Join(t.TempDir(), "events.md")
	cfg, _ := testConfig(t, "  test_ok: {schedule: '17 * * * *', watch: ["+drafts+"]}\n")
	s := New(cfg, io.Discard)
	tk := s.tasks[0]
	now := time.Now()

	s.enqueue(tk, "")
	req := <-s.queue
	if s.putOff(req, now) {
		t.Fatal("an unchanged file put the run off")
	}
	os.WriteFile(drafts, []byte("v1"), 0o644)
	if !s.putOff(req, now) || tk.busy || tk.next.IsZero() {
		t.Fatalf("not put off: busy=%v next=%v", tk.busy, tk.next)
	}
	s.checkWatches(now.Add(5 * time.Second))
	if len(s.queue) != 0 {
		t.Fatal("ran before the file was quiet")
	}
	s.checkWatches(now.Add(10 * time.Second))
	if len(s.queue) != 1 {
		t.Fatal("not started once the file was quiet")
	}
	req = <-s.queue
	if s.putOff(req, now.Add(11*time.Second)) {
		t.Fatal("put off again although the file is quiet")
	}
	os.WriteFile(drafts, []byte("v2 longer"), 0o644)
	if s.putOff(request{t: tk, ticket: "t1"}, now) {
		t.Fatal("a Natlas request was put off")
	}
}

// skip_if_busy: a due slot is skipped (not queued) while another job runs; otherwise it queues.
func TestSkipIfBusy(t *testing.T) {
	cfg, _ := testConfig(t, "  test_ok: {schedule: '0 * * * *', skip_if_busy: true}\n")
	var out bytes.Buffer
	s := New(cfg, &out)
	tk := s.tasks[0]
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.Local)
	tk.next = now
	s.running = true
	s.enqueueDue(now)
	if len(s.queue) != 0 || !tk.next.Equal(now.Add(time.Hour)) || !strings.Contains(out.String(), "slot skipped") {
		t.Fatalf("busy: queued=%d next=%v\n%s", len(s.queue), tk.next, out.String())
	}
	s.running = false
	tk.next = now.Add(time.Hour)
	s.enqueueDue(now.Add(time.Hour))
	if len(s.queue) != 1 {
		t.Fatal("idle: not queued")
	}
}

// run_at_start: a cron job also runs once when the scheduler starts.
func TestRunAtStart(t *testing.T) {
	cfg, _ := testConfig(t, "  test_ok: {schedule: '0 3 1 1 *', run_at_start: true}\n")
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	New(cfg, &out).Run(ctx)
	if !strings.Contains(out.String(), "fine") {
		t.Errorf("did not run at start:\n%s", out.String())
	}
}

// recorder collects hook calls.
type recorder struct {
	ready    chan struct{}
	started  chan Info
	finished chan Info
}

func (r *recorder) Ready()             { close(r.ready) }
func (r *recorder) JobStarted(i Info)  { r.started <- i }
func (r *recorder) JobFinished(i Info) { r.finished <- i }

// Submit runs a job on request: hooks see start and end with the run's log tail; a dry run
// records no state and sends no alert; a busy or start-up job is refused.
func TestSubmitAndHooks(t *testing.T) {
	cfg, dir := testConfig(t, "  test_ok: {schedule: '@manual'}\n  test_fail: {schedule: '0 4 * * *'}\n  test_block: {schedule: '@manual'}\n  hello: {schedule: '@startup', command: [true]}\n")
	s := New(cfg, &bytes.Buffer{})
	rec := &recorder{ready: make(chan struct{}), started: make(chan Info, 8), finished: make(chan Info, 8)}
	s.SetHooks(rec)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done }) // Run still writes logs and state until it returns; the temp folder goes after that
	<-rec.ready
	<-rec.started // the @startup job
	<-rec.finished

	if err := s.Submit("test_ok", false, "t1"); err != nil {
		t.Fatal(err)
	}
	if st := <-rec.started; st.Ticket != "t1" || st.Reason != "natlas" {
		t.Errorf("started: %+v", st)
	}
	fin := <-rec.finished
	if fin.Status != "ok" || fin.Summary != "fine" || fin.Err != nil || len(fin.Tail) < 2 || !strings.Contains(fin.Tail[len(fin.Tail)-1], "Completed") {
		t.Errorf("finished: %+v", fin)
	}

	if err := s.Submit("test_fail", true, "t2"); err != nil {
		t.Fatal(err)
	}
	<-rec.started
	if fin := <-rec.finished; fin.Status != "fail" || !fin.DryRun {
		t.Errorf("dry fail: %+v", fin)
	}
	st, _ := state.Load(filepath.Join(dir, "state.json"))
	if _, ok := st.Jobs["test_fail"]; ok {
		t.Error("dry run recorded state")
	}
	if msgs := outboxMessages(t, dir); len(msgs) != 0 {
		t.Errorf("dry run alerted: %v", msgs)
	}

	if err := s.Submit("test_block", false, "t3"); err != nil {
		t.Fatal(err)
	}
	<-rec.started
	if err := s.Submit("test_block", false, "t4"); !errors.Is(err, ErrBusy) {
		t.Errorf("second submit: %v", err)
	}
	if err := s.Submit("hello", false, "t5"); !errors.Is(err, ErrNotAJob) {
		t.Errorf("startup job: %v", err)
	}
	if err := s.Submit("nope", false, "t6"); !errors.Is(err, ErrUnknown) {
		t.Errorf("unknown: %v", err)
	}
	if s.NextRun("test_fail").IsZero() || !s.Scheduled("test_ok") || s.Scheduled("nope") {
		t.Error("NextRun/Scheduled")
	}
	release <- struct{}{}
}

// Tail keeps the last lines and works out skip/ok/fail.
func TestTail(t *testing.T) {
	tl := NewTail(2)
	tl.Write([]byte("[t] [START] [j] go\n[t] [SKIP ] [j] nothing to do\n[t] [ OK  ] [j] Completed\npartial"))
	if l := tl.Lines(); len(l) != 2 || l[1] != "partial" {
		t.Errorf("lines %q", l)
	}
	if st, sum := tl.Outcome(nil); st != "ok" || sum != "Completed" {
		t.Errorf("Completed counts as the job's own OK here: %s %q", st, sum)
	}
	tl2 := NewTail(10)
	tl2.Write([]byte("[t] [SKIP ] [j] fresh\n"))
	if st, sum := tl2.Outcome(nil); st != "skip" || sum != "fresh" {
		t.Errorf("skip: %s %q", st, sum)
	}
	if st, sum := tl2.Outcome(errors.New("bad\nmore")); st != "fail" || sum != "bad" {
		t.Errorf("fail: %s %q", st, sum)
	}
}
