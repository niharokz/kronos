package backup

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
)

const testPassword = "correct horse $battery"

func serverCtx(t *testing.T, options map[string]any, dry bool) (c *testServer) {
	t.Helper()
	workFactor = 4
	t.Setenv(PasswordEnv, testPassword)
	ctx, vault, _, out := testCtx(t, options, dry)
	dir := filepath.Dir(vault)
	s := &testServer{src: filepath.Join(dir, "server"), dest: filepath.Join(dir, "locked"), out: out}
	s.run = func() error { return serverBackup(ctx) }
	s.next = func() { ctx.Now = ctx.Now.Add(24 * time.Hour) }
	s.now = ctx.Now
	s.outbox = filepath.Join(dir, "outbox")
	for _, d := range []string{s.src, s.dest, s.outbox} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range map[string]string{"server": s.src, "server_backups": s.dest, "outbox": s.outbox, "logs": filepath.Join(dir, "logs")} {
		ctx.Cfg.Paths[k] = v
	}
	return s
}

type testServer struct {
	src, dest, outbox string
	out               *bytes.Buffer
	run               func() error
	next              func()
	now               time.Time
}

func (s *testServer) archives(t *testing.T) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(s.dest, "*"+lockedExt))
	return m
}

// unlock opens an archive as a person would and returns its entries.
func unlock(t *testing.T, path, pw string) map[string]string {
	t.Helper()
	id, err := age.NewScryptIdentity(pw)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := age.Decrypt(f, id)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(t.TempDir(), "plain.tar.gz")
	put(t, plain, string(b))
	return entries(t, plain)
}

// The archive opens with the password only, holds the included files and README.md, and shows no secret outside.
func TestServerBackupLocked(t *testing.T) {
	s := serverCtx(t, map[string]any{
		"include": []any{"docker/.env", "docker/*/.env", "docker/*/keys", "docker/*/config*", "docker/*", "../../etc", "nope/*"},
		"exclude": []any{"index-*", "big"},
	}, false)
	put(t, filepath.Join(s.src, "docker", ".env"), "SECRET=abc")
	put(t, filepath.Join(s.src, "docker", "relay", "keys", "app.jks"), "key")
	put(t, filepath.Join(s.src, "docker", "sync", "config", "index-v2", "1.ldb"), "db")
	_ = os.Symlink("/elsewhere/docker/.env", filepath.Join(s.src, "docker", "relay", ".env"))
	if err := s.run(); err != nil {
		t.Fatalf("%v\n%s", err, s.out)
	}
	files := s.archives(t)
	if len(files) != 1 || filepath.Base(files[0]) != "server_20261121_035500.tar.gz.age" {
		t.Fatalf("archives %v", files)
	}
	if info, _ := os.Stat(files[0]); info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", info.Mode().Perm())
	}
	got := unlock(t, files[0], testPassword)
	if got["docker/.env"] != "SECRET=abc" || got["docker/relay/keys/app.jks"] != "key" || got["docker/relay/.env"] != "-> /elsewhere/docker/.env" {
		t.Errorf("entries %v", got)
	}
	if _, ok := got["docker/sync/config/index-v2/1.ldb"]; ok {
		t.Error("excluded folder saved")
	}
	if r := got["README.md"]; !strings.Contains(r, "| `docker` | 2 |") || !strings.Contains(r, "etc (not found)") || strings.Contains(r, "nope") {
		t.Errorf("README:\n%s", r)
	}
	if err := verifyLocked(files[0], "another password", 1); err == nil {
		t.Error("opened with a wrong password")
	}
	raw, _ := os.ReadFile(files[0])
	if bytes.Contains(raw, []byte("SECRET")) || strings.Contains(s.out.String(), testPassword) {
		t.Error("a secret is readable")
	}
	how, _ := os.ReadFile(filepath.Join(s.dest, howToName))
	if !strings.Contains(string(how), "age -d") || strings.Contains(string(how), testPassword) {
		t.Errorf("how to open:\n%s", how)
	}
}

// Gaps: the rest is saved, one message when the list changes, one when all is well again.
func TestServerBackupGapsToldOnce(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	s := serverCtx(t, map[string]any{"max_file_kb": 1}, false)
	locked, big := filepath.Join(s.src, "docker", "locked.yml"), filepath.Join(s.src, "docker", "big.bin")
	put(t, filepath.Join(s.src, "docker", "a.yml"), "a")
	put(t, locked, "x")
	put(t, big, strings.Repeat("x", 2000))
	put(t, filepath.Join(s.src, "docker", "shut", "in.yml"), "x")
	_ = os.Symlink("/elsewhere/other.env", filepath.Join(s.src, "docker", "link.env"))
	_ = os.Chmod(locked, 0)
	shut := filepath.Join(s.src, "docker", "shut")
	_ = os.Chmod(shut, 0)
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	messages := func(want int) string {
		t.Helper()
		m, _ := filepath.Glob(filepath.Join(s.outbox, "*"))
		if len(m) != want {
			t.Fatalf("%d messages, want %d", len(m), want)
		}
		all := ""
		for _, f := range m {
			b, _ := os.ReadFile(f)
			all += string(b)
		}
		return all
	}
	for range 2 {
		if err := s.run(); err != nil {
			t.Fatalf("%v\n%s", err, s.out)
		}
		s.next()
		text := messages(1)
		for _, w := range []string{"docker/locked.yml (no permission)", "docker/shut (no permission)", "docker/big.bin (too large", "docker/link.env (a link"} {
			if !strings.Contains(text, w) {
				t.Errorf("no %q in\n%s", w, text)
			}
		}
	}
	if got := unlock(t, s.archives(t)[1], testPassword); got["docker/a.yml"] != "a" || !strings.Contains(got["README.md"], "locked.yml (no permission)") {
		t.Errorf("entries %v", got)
	}
	_ = os.Chmod(locked, 0o600)
	_ = os.Chmod(shut, 0o755)
	_ = os.Remove(big)
	_ = os.Remove(filepath.Join(s.src, "docker", "link.env"))
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(messages(2), "everything is saved again") {
		t.Error("no message that all is well")
	}
}

// Over max_kb: kept, and reported.
func TestServerBackupTooLarge(t *testing.T) {
	s := serverCtx(t, map[string]any{"max_kb": 0}, false)
	put(t, filepath.Join(s.src, "a"), "a")
	if err := s.run(); err != nil {
		t.Fatal(err)
	}
	if len(s.archives(t)) != 1 || !strings.Contains(s.out.String(), "archive is larger") {
		t.Errorf("output:\n%s", s.out)
	}
}

func TestServerBackupRetentionAndDryRun(t *testing.T) {
	for _, dry := range []bool{true, false} {
		s := serverCtx(t, nil, dry)
		put(t, filepath.Join(s.src, "docker", ".env"), "x")
		old, other := filepath.Join(s.dest, "server_20261001_040100.tar.gz.age"), filepath.Join(s.dest, "mine.tar.gz.age")
		for _, p := range []string{old, other} {
			put(t, p, "x")
			_ = os.Chtimes(p, s.now.Add(-31*24*time.Hour), s.now.Add(-31*24*time.Hour))
		}
		if err := s.run(); err != nil {
			t.Fatal(err)
		}
		_, oldErr := os.Stat(old)
		if _, err := os.Stat(other); err != nil {
			t.Error("another file was deleted")
		}
		if dry {
			if n := len(list(t, s.dest)); n != 2 || oldErr != nil || !strings.Contains(s.out.String(), "~ would delete "+old) {
				t.Errorf("dry run: %d files, %v\n%s", n, oldErr, s.out)
			}
		} else if oldErr == nil || len(s.archives(t)) != 2 {
			t.Errorf("old archive kept: %v", s.archives(t))
		}
	}
}

func TestServerBackupRefuses(t *testing.T) {
	s := serverCtx(t, nil, false)
	if err := s.run(); err == nil || !strings.Contains(err.Error(), "nothing to save") {
		t.Errorf("empty source: %v", err)
	}
	put(t, filepath.Join(s.src, "a"), "a")
	for _, pw := range []string{"", "sixsix"} {
		t.Setenv(PasswordEnv, pw)
		if err := s.run(); err == nil || !strings.Contains(err.Error(), PasswordEnv) || (pw != "" && strings.Contains(err.Error(), "\""+pw)) {
			t.Errorf("password %q: %v", pw, err)
		}
	}
	t.Setenv(PasswordEnv, testPassword)
	_ = os.Remove(s.dest)
	if err := s.run(); err == nil || !strings.Contains(err.Error(), "KRONOS_SERVER_BACKUP") {
		t.Errorf("missing folder: %v", err)
	}
	if len(s.archives(t)) != 0 {
		t.Error("something was written")
	}
}
