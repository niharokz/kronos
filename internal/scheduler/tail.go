package scheduler

import (
	"bytes"
	"strings"
	"sync"
)

// Tail keeps the last lines written to it (one job run's log), for Natlas.
type Tail struct {
	mu      sync.Mutex
	max     int
	lines   []string
	partial []byte
	sawOK   bool   // the job logged an OK line of its own
	sawSkip bool   // the job logged a SKIP line
	last    string // its last OK/SKIP/WARN/FAIL message
}

// NewTail returns a Tail that keeps max lines.
func NewTail(max int) *Tail { return &Tail{max: max} }

// Write splits p into lines and keeps the newest ones.
func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.partial = append(t.partial, p...)
	for {
		i := bytes.IndexByte(t.partial, '\n')
		if i < 0 {
			break
		}
		t.add(strings.TrimRight(string(t.partial[:i]), "\r"))
		t.partial = t.partial[i+1:]
	}
	return len(p), nil
}

// add stores one line and notes its log level.
func (t *Tail) add(line string) {
	t.lines = append(t.lines, line)
	if len(t.lines) > t.max {
		t.lines = t.lines[len(t.lines)-t.max:]
	}
	level, msg, ok := parseLogLine(line)
	if !ok {
		return
	}
	switch level {
	case "OK":
		t.sawOK = true
		t.last = msg
	case "SKIP":
		t.sawSkip = true
		t.last = msg
	case "WARN", "FAIL":
		t.last = msg
	}
}

// Lines returns the kept lines (a trailing partial line included).
func (t *Tail) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := append([]string(nil), t.lines...)
	if len(t.partial) > 0 {
		out = append(out, string(t.partial))
	}
	if len(out) > t.max {
		out = out[len(out)-t.max:]
	}
	return out
}

// Outcome is the run's status (ok | skip | fail) and a one-line summary.
func (t *Tail) Outcome(err error) (status, summary string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if err != nil {
		msg, _, _ := strings.Cut(err.Error(), "\n")
		return "fail", msg
	}
	if t.sawSkip && !t.sawOK {
		return "skip", t.last
	}
	return "ok", t.last
}

// parseLogLine splits "[ts] [LEVEL] [job] message" into level and message.
func parseLogLine(line string) (level, msg string, ok bool) {
	parts := strings.SplitN(line, "] ", 4)
	if len(parts) < 4 || !strings.HasPrefix(parts[1], "[") {
		return "", "", false
	}
	return strings.TrimSpace(strings.TrimPrefix(parts[1], "[")), parts[3], true
}
