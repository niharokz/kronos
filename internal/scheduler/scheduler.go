// Package scheduler decides when jobs run.
//
// Schedules (schedule: in kronos.yml):
//
//	"30 2 * * *"  cron, 5 fields, container local time
//	@startup      once each time Kronos starts
//	@daemon       kept running; restarted on exit (30 s backoff, gives up after 5)
//	@manual       never on its own — only `kronos run <job>` or a watch
//
// Any job can also have watch: [files] — it then also runs ~10–20 s after
// one of those files changes (debounced, so a burst of saves runs it once). A
// run whose file changes while it waits in the queue is put off until it is quiet again.
//
// Jobs run one at a time, in the order they become due, exactly like
// Taskmaster: a job's next run is computed from when it finished, so an
// overrun skips a slot instead of piling up. On start, a cron job whose last
// scheduled slot (within settings.catch_up_hours) was missed — the host was
// off — runs once to catch up, in slot order. A job with skip_if_busy: true
// skips a slot instead of waiting when another job is running or queued; one with
// run_at_start: true also runs once at start (after the @startup jobs, before catch-ups).
package scheduler

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/state"
)

// Kind is how a job is triggered.
type Kind int

const (
	Cron Kind = iota
	Startup
	Daemon
	Manual
)

const (
	daemonBackoff    = 30 * time.Second
	daemonMaxCrashes = 5
)

// ParseSchedule classifies a schedule string; cron strings are parsed.
func ParseSchedule(s string) (Kind, cron.Schedule, error) {
	switch s {
	case "@startup":
		return Startup, nil, nil
	case "@daemon":
		return Daemon, nil, nil
	case "@manual":
		return Manual, nil, nil
	}
	sched, err := cron.ParseStandard(s)
	if err != nil {
		return Cron, nil, fmt.Errorf("invalid schedule %q: %v", s, err)
	}
	return Cron, sched, nil
}

// Prev returns the latest scheduled time in (now-window, now], or zero.
func Prev(sched cron.Schedule, now time.Time, window time.Duration) time.Time {
	var last time.Time
	for t := sched.Next(now.Add(-window)); !t.After(now); t = sched.Next(t) {
		last = t
	}
	return last
}

type task struct {
	job   config.Job
	kind  Kind
	sched cron.Schedule
	next  time.Time
	busy  bool // queued or running: never queued twice

	watches []*watched
	daemon  *daemonState
}

type watched struct {
	path      string
	sig       string
	pending   bool
	changedAt time.Time
}

type daemonState struct {
	running bool
	crashes int
	retryAt time.Time
	stop    context.CancelFunc
	done    chan struct{}
}

type request struct {
	t      *task
	reason string
	dry    bool   // dry run (Natlas "Dry run")
	ticket string // Natlas request id, "" for the scheduler's own runs
}

// Info describes one run for Hooks: filled at start, completed when it finishes.
type Info struct {
	Job      string
	Reason   string
	DryRun   bool
	Ticket   string // Natlas request id ("" = not from Natlas)
	Started  time.Time
	Duration time.Duration
	Err      error
	Status   string   // ok | fail | skip
	Summary  string   // the run's last OK/SKIP/WARN/FAIL message
	Tail     []string // last log lines of this run
}

// Hooks are told about every run (the Natlas bridge keeps jobs.md and runs.md current with them).
type Hooks interface {
	Ready()             // the schedule is computed (after start-up queueing)
	JobStarted(r Info)  // a run begins
	JobFinished(r Info) // a run ended; NextRun already shows its next slot
}

// Scheduler runs the configured jobs.
type Scheduler struct {
	cfg   *config.Config
	log   *job.Logger
	out   io.Writer
	tasks []*task
	hooks Hooks

	mu      sync.Mutex
	queue   chan request
	running bool // the worker is executing a job
}

// TailLines is how many log lines of a run are kept for Hooks.
const TailLines = 40

// SetHooks registers the run observer (call before Run).
func (s *Scheduler) SetHooks(h Hooks) { s.hooks = h }

// Errors from Submit, worded for a person reading Natlas.
var (
	ErrUnknown = fmt.Errorf("no such job is scheduled")
	ErrBusy    = fmt.Errorf("the job is already running or queued")
	ErrNotAJob = fmt.Errorf("this job runs at start or always; it cannot be started on request")
)

// Submit queues one run of a scheduled job now (Natlas). It never runs two copies of a job.
func (s *Scheduler) Submit(name string, dry bool, ticket string) error {
	t := s.task(name)
	if t == nil {
		return ErrUnknown
	}
	if t.kind == Daemon || t.kind == Startup {
		return ErrNotAJob
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.busy {
		return ErrBusy
	}
	t.busy = true
	t.next = time.Time{}
	reason := "natlas"
	if dry {
		reason = "natlas dry run"
	}
	s.queue <- request{t: t, reason: reason, dry: dry, ticket: ticket}
	return nil
}

// Busy reports whether the named job is running or waiting in the queue.
func (s *Scheduler) Busy(name string) bool {
	t := s.task(name)
	if t == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return t.busy
}

// NextRun is the job's next scheduled slot (zero when none or while it is queued).
func (s *Scheduler) NextRun(name string) time.Time {
	t := s.task(name)
	if t == nil {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return t.next
}

// Scheduled reports whether the job is loaded (enabled, valid, implemented).
func (s *Scheduler) Scheduled(name string) bool { return s.task(name) != nil }

func (s *Scheduler) task(name string) *task {
	for _, t := range s.tasks {
		if t.job.Name == name {
			return t
		}
	}
	return nil
}

// New validates every job. A job with a bad schedule or no implementation
// is logged, alerted and skipped — it never stops the others.
func New(cfg *config.Config, out io.Writer) *Scheduler {
	s := &Scheduler{cfg: cfg, out: out, log: job.NewLogger("kronos", cfg.Paths["logs"], out)} // kronos.yml: paths.logs
	for _, j := range cfg.Jobs {
		if !j.IsEnabled() { // kronos.yml: jobs.<name>.enabled
			s.log.Info("Skipped %s: disabled", j.Name)
			continue
		}
		kind, sched, err := ParseSchedule(j.Schedule) // kronos.yml: jobs.<name>.schedule
		if err == nil && len(j.Command) == 0 {        // kronos.yml: jobs.<name>.command
			if _, ok := job.Lookup(j.Name); !ok {
				err = fmt.Errorf("no Go job is registered as %q and it has no command:", j.Name)
			}
		}
		if err != nil {
			s.fail(j.Name, fmt.Sprintf("%v – job skipped", err))
			continue
		}
		t := &task{job: j, kind: kind, sched: sched}
		for _, p := range j.Watch { // kronos.yml: jobs.<name>.watch
			t.watches = append(t.watches, &watched{path: p, sig: signature(p)})
		}
		if kind == Daemon {
			t.daemon = &daemonState{}
		}
		s.tasks = append(s.tasks, t)
		s.log.Info("Loaded %s: %s", j.Name, j.Description)
	}
	s.queue = make(chan request, len(s.tasks)*4+8)
	return s
}

// Run schedules jobs until ctx is cancelled, then lets the running job
// finish and stops daemons.
func (s *Scheduler) Run(ctx context.Context) {
	s.log.Info("Started")
	now := time.Now()

	for _, t := range s.tasks {
		switch {
		case t.kind == Startup:
			s.enqueue(t, "")
		case t.kind == Cron && t.job.RunAtStart: // kronos.yml: jobs.<name>.run_at_start
			s.enqueue(t, "start")
		}
	}
	s.catchUp(now)
	s.mu.Lock()
	for _, t := range s.tasks {
		if t.kind == Cron && !t.busy {
			t.next = t.sched.Next(now)
		}
	}
	s.mu.Unlock()
	if s.hooks != nil {
		s.hooks.Ready()
	}

	workerDone := make(chan struct{})
	go s.worker(ctx, workerDone)

	tick := time.NewTicker(time.Duration(s.cfg.Settings.TickSeconds) * time.Second) // kronos.yml: settings.tick_seconds
	defer tick.Stop()
	s.superviseDaemons(ctx)
	for {
		select {
		case <-ctx.Done():
			s.log.Info("Stopping")
			<-workerDone
			s.stopDaemons()
			s.log.Info("Stopped")
			return
		case now := <-tick.C:
			s.enqueueDue(now)
			s.checkWatches(now)
			s.superviseDaemons(ctx)
		}
	}
}

// catchUp queues cron jobs whose last slot was missed while Kronos was down.
func (s *Scheduler) catchUp(now time.Time) {
	st, err := state.Load(s.cfg.Paths["state"]) // kronos.yml: paths.state
	if err != nil {
		s.log.Warn("%v", err)
	}
	window := time.Duration(s.cfg.Settings.CatchUpHours) * time.Hour // kronos.yml: settings.catch_up_hours

	type missed struct {
		t    *task
		slot time.Time
	}
	var list []missed
	for _, t := range s.tasks {
		if t.kind != Cron || !t.job.CatchesUp() { // kronos.yml: jobs.<name>.catch_up
			continue
		}
		last, ran := st.Jobs[t.job.Name]
		if !ran {
			continue // never ran under Kronos: nothing to catch up
		}
		if slot := Prev(t.sched, now, window); !slot.IsZero() && last.LastRun.Before(slot) {
			list = append(list, missed{t, slot})
		}
	}
	sort.SliceStable(list, func(i, k int) bool { return list[i].slot.Before(list[k].slot) })
	for _, m := range list {
		s.enqueue(m.t, "catch-up for "+m.slot.Format("2006-01-02 15:04"))
	}
}

func (s *Scheduler) enqueueDue(now time.Time) {
	for _, t := range s.tasks {
		s.mu.Lock()
		due := t.kind == Cron && !t.next.IsZero() && !now.Before(t.next) // t.next is also set by the worker
		s.mu.Unlock()
		if !due {
			continue
		}
		if t.job.SkipIfBusy && s.busy() { // kronos.yml: jobs.<name>.skip_if_busy
			s.mu.Lock()
			t.next = t.sched.Next(now)
			s.mu.Unlock()
			job.NewLogger(t.job.Name, s.cfg.Paths["logs"], s.out).Skip("Another job is running – this slot skipped")
			continue
		}
		s.enqueue(t, "")
	}
}

// busy reports whether a job is running or waiting in the queue.
func (s *Scheduler) busy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running || len(s.queue) > 0
}

func (s *Scheduler) enqueue(t *task, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.busy {
		return
	}
	t.busy = true
	t.next = time.Time{}
	s.queue <- request{t: t, reason: reason}
}

// worker runs queued jobs one at a time.
func (s *Scheduler) worker(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-s.queue:
			if s.putOff(req, time.Now()) {
				continue
			}
			s.mu.Lock()
			s.running = true
			s.mu.Unlock()
			info := s.execute(req)
			s.mu.Lock()
			s.running = false
			req.t.busy = false
			if req.t.kind == Cron {
				req.t.next = req.t.sched.Next(time.Now())
			}
			for _, w := range req.t.watches {
				w.sig, w.pending = signature(w.path), false // ignore the job's own writes
			}
			s.mu.Unlock()
			if s.hooks != nil {
				s.hooks.JobFinished(info)
			}
		}
	}
}

// execute runs one queued request and reports how it went. Dry runs write no log file,
// no state and send no alert, like `kronos run --dry-run`.
func (s *Scheduler) execute(req request) Info {
	t, reason := req.t, req.reason
	tail := NewTail(TailLines)
	out := io.MultiWriter(s.out, tail) // this run's lines also go to its tail
	logDir := s.cfg.Paths["logs"]      // kronos.yml: paths.logs
	if req.dry {
		logDir = ""
	}
	logger := job.NewLogger(t.job.Name, logDir, out)
	desc := t.job.Description
	if reason != "" {
		desc = fmt.Sprintf("%s (%s)", desc, reason)
	}
	info := Info{Job: t.job.Name, Reason: reason, DryRun: req.dry, Ticket: req.ticket, Started: time.Now()}
	if s.hooks != nil {
		s.hooks.JobStarted(info)
	}
	logger.Start("%s", desc)

	err := ExecuteWith(s.cfg, t.job, Options{Reason: reason, DryRun: req.dry}, out)
	info.Duration, info.Err = time.Since(info.Started), err
	if !req.dry {
		if recErr := state.Record(s.cfg.Paths["state"], t.job.Name, info.Started, info.Duration, err); recErr != nil {
			s.log.Warn("State not saved: %v", recErr)
		}
	}
	info.Status, info.Summary = tail.Outcome(err)
	if err != nil {
		logger.Fail("%v", err)
		if !req.dry {
			Alert(s.cfg, s.log, t.job.Name, err.Error())
		}
	} else {
		logger.OK("Completed")
	}
	info.Tail = tail.Lines()
	return info
}

func (s *Scheduler) fail(name, msg string) {
	job.NewLogger(name, s.cfg.Paths["logs"], s.out).Fail("%s", msg)
	Alert(s.cfg, s.log, name, msg)
}

// ── Watches ─────────────────────────────────────────────────────────────

func (s *Scheduler) checkWatches(now time.Time) {
	for _, t := range s.tasks {
		for _, w := range t.watches {
			s.mu.Lock()
			if t.busy {
				s.mu.Unlock()
				continue
			}
			sig := signature(w.path)
			fire := false
			switch {
			case sig != w.sig:
				w.sig, w.pending, w.changedAt = sig, true, now
			case w.pending && now.Sub(w.changedAt) >= s.quiet():
				w.pending, fire = false, true
			}
			s.mu.Unlock()
			if fire {
				s.enqueue(t, "changed: "+filepath.Base(w.path))
				break
			}
		}
	}
}

// quiet is how long a watched file must stay unchanged before its job runs.
func (s *Scheduler) quiet() time.Duration {
	return time.Duration(s.cfg.Settings.TickSeconds) * time.Second // kronos.yml: settings.tick_seconds
}

// putOff drops a queued run whose watched file has just changed; checkWatches queues it
// again once the file is quiet. A run asked for by hand (Natlas) is never put off.
func (s *Scheduler) putOff(req request, now time.Time) bool {
	t := req.t
	if req.ticket != "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	wait := false
	for _, w := range t.watches {
		if sig := signature(w.path); sig != w.sig {
			w.sig, w.pending, w.changedAt = sig, true, now
		}
		wait = wait || w.pending && now.Sub(w.changedAt) < s.quiet()
	}
	if !wait {
		return false
	}
	t.busy = false
	if t.kind == Cron {
		t.next = t.sched.Next(now)
	}
	return true
}

// signature identifies a file version by size and modification time.
func signature(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return "missing"
	}
	return fmt.Sprintf("%d/%d", info.Size(), info.ModTime().UnixNano())
}

// ── Daemons ─────────────────────────────────────────────────────────────

func (s *Scheduler) superviseDaemons(ctx context.Context) {
	for _, t := range s.tasks {
		d := t.daemon
		if d == nil {
			continue
		}
		s.mu.Lock()
		start := !d.running && d.crashes < daemonMaxCrashes && !time.Now().Before(d.retryAt) && ctx.Err() == nil
		if start {
			d.running = true
		}
		s.mu.Unlock()
		if start {
			s.startDaemon(ctx, t)
		}
	}
}

func (s *Scheduler) startDaemon(parent context.Context, t *task) {
	d := t.daemon
	ctx, cancel := context.WithCancel(parent)
	d.stop, d.done = cancel, make(chan struct{})
	logger := job.NewLogger(t.job.Name, s.cfg.Paths["logs"], s.out)
	logger.Daemon("Started")

	go func() {
		defer close(d.done)
		err := runDaemon(ctx, s.cfg, t.job, s.out)
		if ctx.Err() != nil {
			return // stopped on purpose
		}
		s.mu.Lock()
		d.running = false
		d.crashes++
		d.retryAt = time.Now().Add(daemonBackoff)
		crashes := d.crashes
		s.mu.Unlock()
		reason := "exited"
		if err != nil {
			reason = err.Error()
		}
		if crashes >= daemonMaxCrashes {
			s.fail(t.job.Name, fmt.Sprintf("Crashed %d times – giving up (%s)", crashes, reason))
			return
		}
		logger.Warn("Crashed (%d/%d): %s – restarting in %s", crashes, daemonMaxCrashes, reason, daemonBackoff)
	}()
}

// runDaemon runs a daemon until it exits or ctx is cancelled.
func runDaemon(ctx context.Context, cfg *config.Config, j config.Job, out io.Writer) (err error) {
	if len(j.Command) > 0 {
		return runCommand(ctx, cfg, j, false, out, 0)
	}
	fn, ok := job.Lookup(j.Name)
	if !ok {
		return fmt.Errorf("no Go job is registered as %q", j.Name)
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("crashed: %v", r)
		}
	}()
	return fn(job.NewCtx(ctx, cfg, j, false, out))
}

func (s *Scheduler) stopDaemons() {
	for _, t := range s.tasks {
		d := t.daemon
		if d == nil || d.stop == nil {
			continue
		}
		d.stop()
		select {
		case <-d.done:
			job.NewLogger(t.job.Name, s.cfg.Paths["logs"], s.out).Info("Stopped cleanly")
		case <-time.After(30 * time.Second):
			job.NewLogger(t.job.Name, s.cfg.Paths["logs"], s.out).Warn("Did not stop within 30s")
		}
	}
}
