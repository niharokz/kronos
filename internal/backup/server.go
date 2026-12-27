package backup

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"filippo.io/age"

	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/outbox"
	"gitlab.com/niharokz/kronos/internal/store"
)

// server_backup packs .env files, passwords, keys and small settings that exist only on the server into
// one .tar.gz, locked with the password from .env (age, passphrase mode).
//
// Options:
//
//	prefix       server   file name: <prefix>_YYYYMMDD_HHMMSS.tar.gz.age
//	keep_days    30       delete this prefix's archives older than this (0 = keep all)
//	include      ["*"]    paths below paths.server to save (glob per path part)
//	exclude      []       names or paths below paths.server to leave out (glob)
//	max_file_kb  300      larger files are left out and reported
//	max_kb       1024     an archive over this is kept, but reported
//
// The archive starts with README.md (what is in it, what is missing, how to restore). Beside the
// archives lies HOW-TO-OPEN.md. What could not be saved is sent to Telegram when the list changes.

func init() { job.Register("server_backup", serverBackup) }

// PasswordEnv names the environment variable with the archive password. It is not an option in
// kronos.yml, so it is in no config dump, log or Natlas file.
const PasswordEnv = "KRONOS_BACKUP_PASSWORD"

const (
	lockedExt   = ".tar.gz.age"
	minPassword = 7
	howToName   = "HOW-TO-OPEN.md"
	missingName = "server_backup_missing.txt" // in paths.logs: what the last run could not save
)

// workFactor is age's scrypt cost, 2^n: 16 needs 64 MB of memory (age's default 18 needs 256 MB,
// the container's whole limit). Tests lower it.
var workFactor = 16

// CheckPassword says what is wrong with the archive password, never the password itself.
func CheckPassword(pw string) error {
	switch {
	case pw == "":
		return fmt.Errorf("%s is empty – set it in .env", PasswordEnv)
	case len([]rune(pw)) < minPassword:
		return fmt.Errorf("%s is too short: at least %d characters", PasswordEnv, minPassword)
	}
	return nil
}

type serverPlan struct {
	src              string
	include, exclude []string
	maxFile          int64
}

type serverStats struct {
	stats
	parts   map[string]*stats // by first folder
	missing []string          // could not be saved
	names   map[string]bool   // base names of the saved files
	outside []string          // links that lead out of paths.server
}

func (s *serverStats) entries() int { return s.files + s.dirs + s.links }

// serverBackup packs settings and state of all services into one locked archive, with a README of what is inside.
func serverBackup(c *job.Ctx) error {
	dest := c.Path("server_backups") // kronos.yml: paths.server_backups (.env KRONOS_SERVER_BACKUP)
	prefix := c.String("prefix", "server")
	if prefix == "" || strings.ContainsAny(prefix, `/\`) {
		return fmt.Errorf("options.prefix %q: want a plain name", prefix)
	}
	keep := c.Int("keep_days", 30)
	plan := serverPlan{
		src:     c.Path("server"), // kronos.yml: paths.server
		include: c.Strings("include", []string{"*"}),
		exclude: c.Strings("exclude", nil),
		maxFile: int64(c.Int("max_file_kb", 300)) << 10,
	}
	pw := os.Getenv(PasswordEnv)
	if err := CheckPassword(pw); err != nil {
		return err
	}
	if info, err := os.Stat(dest); err != nil || !info.IsDir() {
		return fmt.Errorf("folder %s missing – set KRONOS_SERVER_BACKUP in .env and mount it: %v", dest, err)
	}

	// First look: counts and gaps, for README.md at the start of the archive.
	seen, err := plan.walk(c, nil)
	if err != nil {
		return err
	}
	if seen.files == 0 {
		return fmt.Errorf("nothing to save below %s – check the mounts in compose.yml and options.include", plan.src)
	}
	name := fmt.Sprintf("%s_%s%s", prefix, c.Now.Format("20060102_150405"), lockedExt)
	final := filepath.Join(dest, name)

	if c.DryRun {
		fmt.Fprintf(c.Out, "~ would write %s: %d files, %s before compression\n", final, seen.files, size(seen.raw))
		for _, m := range seen.missing {
			fmt.Fprintf(c.Out, "~ not saved: %s\n", m)
		}
		for _, old := range expired(dest, prefix, lockedExt, keep, c.Now, "") {
			fmt.Fprintf(c.Out, "~ would delete %s (older than %d days)\n", old, keep)
		}
		return nil
	}

	removeStaleTmp(c, dest, prefix, lockedExt)
	started := time.Now()
	docs := []doc{{"README.md", serverReadme(c.Now, seen, keep)}}
	tmp := filepath.Join(dest, "."+name+tmpSuffix)
	st, err := plan.write(c, tmp, pw, docs)
	if err == nil {
		if verr := verifyLocked(tmp, pw, st.entries()+len(docs)); verr != nil {
			err = fmt.Errorf("archive check failed, nothing kept: %v", verr)
		}
	}
	if err == nil {
		err = os.Rename(tmp, final)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	info, err := os.Stat(final)
	if err != nil {
		return err
	}
	howTo := filepath.Join(dest, howToName)
	if old, _ := os.ReadFile(howTo); string(old) != howToOpen { // unchanged: nothing to sync
		if err := store.AtomicWrite(howTo, []byte(howToOpen)); err != nil {
			c.Log.Warn("%s not written: %v", howToName, err)
		}
	}
	removed := 0
	for _, old := range expired(dest, prefix, lockedExt, keep, c.Now, final) {
		if err := os.Remove(old); err != nil {
			c.Log.Warn("Old backup not deleted: %v", err)
			continue
		}
		removed++
	}
	c.Log.OK("%s: %d files, %s (%s before compression) in %.1fs, opened and read back; %d old removed",
		name, st.files, size(info.Size()), size(st.raw), time.Since(started).Seconds(), removed)
	if max := int64(c.Int("max_kb", 1024)) << 10; info.Size() > max {
		st.missing = append(st.missing, "the archive is larger than "+size(max)+": shorten options.include")
	}
	return reportMissing(c, st.missing)
}

// reportMissing logs the gaps every night and sends them only when the list is not last night's.
func reportMissing(c *job.Ctx, missing []string) error {
	for _, m := range missing {
		c.Log.Warn("Not saved: %s", m)
	}
	file := filepath.Join(c.Path("logs"), missingName)
	now := strings.Join(missing, "\n")
	old, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.TrimSpace(string(old)) == now {
		return nil
	}
	text := "Server backup: everything is saved again."
	if len(missing) > 0 {
		show := missing
		more := ""
		if len(show) > 15 {
			show, more = show[:15], fmt.Sprintf("\n… and %d more, see README.md in the archive", len(missing)-15)
		}
		text = fmt.Sprintf("Server backup: saved, but look at this (%d):\n%s%s", len(missing), strings.Join(show, "\n"), more)
	}
	if err := c.Notify(outbox.Notice, "Server backup", text); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return store.AtomicWrite(file, []byte(now+"\n")) // after the notice: a failed send is tried again
}

// write streams tar → gzip → age into path and fsyncs it.
func (p serverPlan) write(c *job.Ctx, path, pw string, docs []doc) (*serverStats, error) {
	to, err := age.NewScryptRecipient(pw)
	if err != nil {
		return nil, err
	}
	to.SetWorkFactor(workFactor)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lock, err := age.Encrypt(f, to)
	if err != nil {
		return nil, err
	}
	gz := gzip.NewWriter(lock)
	tw := tar.NewWriter(gz)
	for _, d := range docs {
		h := &tar.Header{Name: d.name, Mode: 0o600, Size: int64(len(d.text)), ModTime: c.Now, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(h); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(tw, d.text); err != nil {
			return nil, err
		}
	}
	st, err := p.walk(c, tw)
	if err != nil {
		return nil, err
	}
	for _, closer := range []io.Closer{tw, gz, lock} {
		if err := closer.Close(); err != nil {
			return nil, err
		}
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	return st, f.Close()
}

// verifyLocked opens the archive with the password and reads all of it.
func verifyLocked(path, pw string, want int) error {
	id, err := age.NewScryptIdentity(pw)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r, err := age.Decrypt(f, id)
	if err != nil {
		return err
	}
	return verifyStream(r, want)
}

// walk saves every included path; with tw nil it only counts and tests what can be read.
func (p serverPlan) walk(c *job.Ctx, tw *tar.Writer) (*serverStats, error) {
	st := &serverStats{parts: map[string]*stats{}, names: map[string]bool{}}
	seen := map[string]bool{} // include patterns may overlap
	for _, pattern := range p.include {
		clean := filepath.Clean("/" + pattern)[1:] // never above paths.server
		roots, err := filepath.Glob(filepath.Join(p.src, clean))
		if err != nil {
			return st, fmt.Errorf("options.include %q: %v", pattern, err)
		}
		sort.Strings(roots)
		if len(roots) == 0 && !strings.ContainsAny(clean, "*?[") { // a pattern may match nothing
			st.miss(clean, "not found")
		}
		for _, root := range roots {
			if err := p.walkOne(c, root, tw, st, seen); err != nil {
				return st, err
			}
		}
	}
	for _, rel := range st.outside { // a link to a shared .env is fine once that .env itself is saved
		if target, _ := os.Readlink(filepath.Join(p.src, rel)); !st.names[filepath.Base(target)] {
			st.miss(rel, "a link to a file that is not saved")
		}
	}
	return st, nil
}

// walkOne goes through one folder: it counts the files, or writes them when there is an archive.
func (p serverPlan) walkOne(c *job.Ctx, root string, tw *tar.Writer, st *serverStats, seen map[string]bool) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if cerr := c.Err(); cerr != nil {
			return cerr
		}
		rel, _ := filepath.Rel(p.src, path)
		rel = filepath.ToSlash(rel)
		if err != nil { // a folder: its entry is written already, its content cannot be listed
			switch {
			case errors.Is(err, fs.ErrNotExist):
				return nil
			case errors.Is(err, fs.ErrPermission):
				st.miss(rel, "no permission")
				return nil
			}
			return fmt.Errorf("%s: %w", rel, err)
		}
		if store.Excluded(rel, p.exclude) || syncthingTemp(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if seen[rel] {
			return nil
		}
		seen[rel] = true
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		switch {
		case info.IsDir():
			st.dirs++
			return addHeader(tw, info, rel+"/", "")
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return fmt.Errorf("%s: %w", rel, err)
			}
			st.links++
			if _, err := os.Stat(path); err != nil {
				st.outside = append(st.outside, rel)
			}
			return addHeader(tw, info, rel, target)
		case !info.Mode().IsRegular():
			return nil // sockets, pipes, devices
		case info.Size() > p.maxFile:
			st.miss(rel, "too large, over "+size(p.maxFile))
			return nil
		}
		before := st.raw
		ok, err := addFile(tw, path, rel, &st.stats)
		if errors.Is(err, fs.ErrPermission) {
			st.miss(rel, "no permission")
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if ok {
			st.files++
			st.names[d.Name()] = true
			top, _, _ := strings.Cut(rel, "/")
			if st.parts[top] == nil {
				st.parts[top] = &stats{}
			}
			st.parts[top].files++
			st.parts[top].raw += st.raw - before
		}
		return nil
	})
}

func (s *serverStats) miss(rel, why string) { s.missing = append(s.missing, rel+" ("+why+")") }

type doc struct{ name, text string }
