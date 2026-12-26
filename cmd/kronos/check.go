package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	plugin "gitlab.com/niharokz/kronos/integrations/natlas"
	"gitlab.com/niharokz/kronos/internal/backup"
	"gitlab.com/niharokz/kronos/internal/config"
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/natlas"
	"gitlab.com/niharokz/kronos/internal/scheduler"
	"gitlab.com/niharokz/kronos/internal/store"
)

// check validates kronos.yml, its folders and the Natlas integration; exit 1 on any FAIL.
func check(cfg *config.Config, out io.Writer) int {
	failed := false
	say := func(level, f string, a ...any) {
		if level == "FAIL" {
			failed = true
		}
		fmt.Fprintf(out, "%-4s  %s\n", level, fmt.Sprintf(f, a...))
	}
	say("ok", "%s: %d jobs, version %s", cfg.File, len(cfg.Jobs), version)

	inConfig := map[string]bool{}
	for _, j := range cfg.Jobs {
		inConfig[j.Name] = true
		if !j.IsEnabled() {
			say("info", "%s: switched off", j.Name)
			continue
		}
		if _, _, err := scheduler.ParseSchedule(j.Schedule); err != nil {
			say("FAIL", "%s: %v", j.Name, err)
		}
		if len(j.Command) > 0 {
			if _, err := exec.LookPath(j.Command[0]); err != nil {
				say("FAIL", "%s: command %q not found", j.Name, j.Command[0])
			}
			for _, a := range j.Command[1:] {
				if strings.HasPrefix(a, "/app/scripts/") {
					if _, err := os.Stat(a); err != nil {
						say("FAIL", "%s: script %s is missing", j.Name, a)
					}
				}
			}
		} else if _, ok := job.Lookup(j.Name); !ok {
			say("FAIL", "%s: no Go job of that name and no command:", j.Name)
		}
	}
	for _, n := range job.Names() {
		if !inConfig[n] {
			say("info", "%s: built in, not in kronos.yml (not scheduled)", n)
		}
	}

	checkDir := func(key string, must bool) {
		dir := cfg.Paths[key]
		if dir == "" {
			return
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			if must {
				say("FAIL", "paths.%s %s is not a folder", key, dir)
			} else {
				say("info", "paths.%s %s does not exist yet (created on first use)", key, dir)
			}
			return
		}
		probe := filepath.Join(dir, ".kronos-check")
		if err := os.WriteFile(probe, nil, 0o600); err != nil {
			say("FAIL", "paths.%s %s is not writable by this user: %v", key, dir, err)
			return
		}
		_ = os.Remove(probe)
		say("ok", "paths.%s writable", key)
	}
	checkDir("vault", true)
	checkDir("logs", false)
	checkDir("outbox", false)
	if j, ok := cfg.Job("notes_backup"); ok && j.IsEnabled() {
		checkDir("backups", true)
	}
	if j, ok := cfg.Job("server_backup"); ok && j.IsEnabled() {
		checkDir("server_backups", true)
		if err := backup.CheckPassword(os.Getenv(backup.PasswordEnv)); err != nil {
			say("FAIL", "server_backup: %v", err)
		}
	}
	if j, ok := cfg.Job("calendar_sync"); ok && j.IsEnabled() {
		if _, err := os.Stat(cfg.Paths["google_token"]); err != nil {
			say("warn", "calendar_sync: %s is missing (see README → Google Calendar)", cfg.Paths["google_token"])
		}
	}
	if j, ok := cfg.Job("watch_gold"); ok && j.IsEnabled() && strings.TrimSpace(j.String("city", "")) == "" {
		say("warn", "watch_gold: no city – set KRONOS_CITY in .env")
	}
	if j, ok := cfg.Job("kshan_weather"); ok && j.IsEnabled() && strings.TrimSpace(j.String("lat", "")) == "" {
		say("info", "kshan_weather: no fallback place (KRONOS_LAT/LON empty) – waits for Kshan's location.md")
	}

	if probs := natlas.ValidatePlugin(plugin.PluginYML); len(probs) > 0 {
		for _, p := range probs {
			say("FAIL", "Natlas plugin.yml: %s", p)
		}
	} else {
		say("ok", "Natlas plugin.yml matches the contract")
	}
	if cfg.Natlas.Enabled {
		checkDir("natlas", false)
		for _, f := range []struct{ name, key string }{{"jobs.md", "jobs"}, {"runs.md", "runs"}} {
			path := filepath.Join(cfg.Paths["natlas"], f.name)
			if _, err := os.Stat(path); err != nil {
				continue
			}
			if _, err := store.LoadRecords(path, f.key, false); err != nil {
				say("FAIL", "%s: %v", f.name, err)
			} else {
				say("ok", "%s parses", f.name)
			}
		}
	} else {
		say("info", "Natlas integration is off (natlas.enabled)")
	}
	if failed {
		return 1
	}
	return 0
}
