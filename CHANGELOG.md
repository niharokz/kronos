# Changelog

Kronos versions. `VERSION` is the one version source; CI checks that it has a section here.
Versions before 1.2.5 are in the table at the end.

## 1.3.3 - 2026-12-29

An event that you add while Kronos works on the list can no longer get lost.

- **Fixed:** `event_update`, `event_archive`, `subscription_update` and `kshan_events` take the lock `event.md.lock` before they change the event file, as Omnimo does. Before, two programs that wrote at the same moment could lose one of the changes. A job waits up to 20 seconds, then it fails and says so.
- **Changed:** the image is built on Alpine 3.23. Alpine 3.20 gets no security fixes any more.

## 1.3.2 - 2026-12-27

Kronos is now on the same Docker network as your other apps, and its settings files look the same as theirs. The jobs are unchanged.

- **Changed: network.** The container joins `homelab` (another name: `KRONOS_NETWORK` in `.env`) instead of a network of its own. It must exist: `docker network create homelab`. Still no open port.
- `compose.yml`, `.env.example` and `Dockerfile`: a header with the date of the last change, and the same order and headings as the other apps.
- Code: one line above each long function says what it does.

## 1.3.1 - 2026-12-26

Every version now gets a release page on GitLab and GitHub, and the README starts with a quick start. The jobs are unchanged.

- **New:** a version's tag makes its release page, from its section in this file (`.gitlab-ci.yml`, `.github/workflows/release.yml`).
- **README:** what Kronos is in one sentence, a quick start, and the new logo.

## 1.3.0 - 2026-12-26

Kronos no longer fetches the weather: the phone does it itself. Install Kshan 0.0.10 first, or its weather stands still.

- **Removed: `kshan_weather`**, and with it `KRONOS_LAT`, `KRONOS_LON` and `KRONOS_PLACE` in `.env`. Kronos no longer reads or writes `logs/kshan/weather/`; that folder can be deleted.
- Nothing to change before the update: a `kshan_weather` block still in `kronos.yml` is ignored, and `kronos check` says so.
- `vault_check` no longer looks at the phone's `weather/location.md`.

## 1.2.10 - 2026-12-26

Every night your passwords, keys and small settings are saved in one locked file in your Backups folder, for 30 days.

- **New: `server_backup`** (daily 04:01): `.env` files, keys and small settings go into one `.tar.gz.age`, locked with a password, opened and read back before it is kept. `README.md` inside explains the content and how to restore; `HOW-TO-OPEN.md` lies beside the files.
- What could not be saved, or a file over 1 MB, gives one Telegram message when that list changes.
- **New in `.env`, needed before the update:** `KRONOS_SERVER_BACKUP`, `KRONOS_SAVE_DOCKER`, `KRONOS_SAVE_STATE`, `KRONOS_BACKUP_PASSWORD` (at least 7 characters, in single quotes).
- Kronos can now read those two folders, read-only. Script jobs do not get the password.
- New library: `filippo.io/age`.

## 1.2.9 - 2026-12-25

- **New: `weekly_digest`** (Sundays 09:15): one Telegram notice with the failed runs of the last 7 days, by job: how often, the last failure and its error, and whether the job is `still failing` or `ok since`. A week without failures says so. It reads the monthly Kronos logs and changes no data file; no phone card, no options.
- Scheduled runs, `kronos run` and real runs from Natlas count; dry runs do not. Secrets in errors are hidden as in the Natlas log. Jobs no longer in `kronos.yml` are left out and named in the job's own log.
- A log that cannot be read, or a week without any run, fails the job with the normal alert instead of reporting "no failures".

## 1.2.8 - 2026-12-25

Schedules in plain words. No job, time or setting changes.

- **Several weekdays and weekday ranges in words**, in Natlas and `kronos list`: `Mon, Thu 09:00`, `Mon–Fri 09:00`. Other shapes are still shown as written.
- **`kronos list` is short:** job, status, last run (without the year), next run, and when it runs in the same words as Natlas, with `at start` and `on change` (was `+watch`). `kronos list -v` adds the cron and the description.

## 1.2.7 - 2026-12-25

- **`vault_check` skips `.trash`:** `kronos.yml.example` sets `exclude: [.trash]`, so conflict copies among deleted notes are no longer reported. The built-in default stays `[]`.
- Removed the 1.2.6 deploy guide: relay's `./build.sh deploy kronos` replaces it.
- `.bck/` is ignored by git and Docker; an old Compose backup file is no longer tracked.

## 1.2.6 - 2026-12-24

- **New: `vault_check`** (03:58, after the backup): Syncthing conflict copies anywhere in the vault, and data files that are broken or missing. One Telegram message and one phone card with file names only; nothing found, nothing sent. Options `exclude`, `notify`, `location_file`. It only reads the vault.
- **Removed: Pulse** (`pulse_watch`, `pulse_rollup`, `kronos pulse-fixture`, `kronos run --sandbox`, the `# Pulse` block in the briefing, paths `pulse` and `daily_logs`). Files in `logs/pulse/` stay.
- **Removed: `untitled_import`.** `inbox/note.md` stays and is still never archived.
- **Removed: `maps_import`, `maps_export`** (paths `maps_inbox` and `locations`, group `places`): Natlas 1.0.4 does this. `data/location.md` is untouched.
- **Timings:** `watch_domains` Mondays 11:35; `kshan_weather` hourly from 05:20 to 23:20 (and at start and on a new location); `kshan_events` when `logs/kshan/events.md` changes, with a backup at :17; `calendar_sync` also at 13:15; `restarted` only after a host reboot.
- Scheduler: a queued run whose watched file changes while it waits is put off until the file has been quiet for one tick (10 s).
- Natlas shows weekly and hour-range schedules in words (`Mon 11:35`, `hourly at :20, 05:20–23:20`).
- Go 1.27. The unstable test `TestSubmitAndHooks` waits for the scheduler to stop before its temp folder is removed.

## 1.2.5 - 2026-12-24

- **Natlas "Kronos" tab.** New `internal/natlas` and `integrations/natlas/` (plugin.yml for Natlas 1.0.4's `view: jobs`, CONTRACT.md). Kronos writes `data/kronos/plugin.yml` (so Natlas only needs `kronos` in natlas.yml), `data/kronos/jobs.md` (every job: schedule in words, next/last run, status, duration, last error, last 40 log lines with secrets redacted, whether Natlas may run it) and answers run requests in `data/kronos/runs.md` (queued → running → done/failed, or refused/expired with the reason). Refusals: unknown, switched-off or start-up jobs, `natlas: off`, a real run of a `natlas: dry` job, a job already running or queued, more than 5 waiting, anything but `dry_run` chosen; requests are keyed by id + requested (Natlas reuses ids), Natlas's ISO times are read; requests older than 15 min expire; inside the nightly batch (02:00–04:05) they wait. Files only, no API or port; a runs.md that does not parse is never wiped; a Natlas write that overwrites a result is undone; Syncthing conflict copies are merged; old runs move to `logs/kronos/runs_YYYYMM.md`.
- **Places.** New `maps_import`: Google Takeout files (zip, `Saved Places.json`, list CSVs) dropped into `data/kronos/inbox/maps/` become new places in `data/location.md` — no duplicates (name within 100 m), no ids, existing lines untouched, appended in Kshan's layout. New `maps_export`: `location.md` → `data/kronos/location.kml` for Google My Maps, Organic Maps or OsmAnd.
- **Agenda:** `daily_update` also reads `calendar-local.md`, so your own calendar entries reach the agenda and the morning briefing.
- **Retired:** `health_website` and its `KRONOS_HEALTH_SITE` mount (HealthWealth replaces the health site). RahiOS fallback paths (`*_old`) are no longer in the defaults.
- **Config:** every job has a `title`, `group`, `description` and `natlas:` mode (run | dry | off) in kronos.yml; paths are relative to the vault (only `vault`, `backups`, `google_token` absolute); new `natlas:` block; `watch:` takes vault-relative files or folders. `watch_rewards` runs 3× a day (09:40, 15:40, 21:40). `pulse_rollup.briefing_at` follows `nimo_briefing`'s time. No two jobs share a minute.
- **Docker:** `compose.yml` (replaces docker-compose.yml), image `kronos:local`, version from the new `VERSION` file, shorter `.env` names: `KRONOS_LAT`, `KRONOS_LON`, `KRONOS_PLACE`, `KRONOS_CITY` (were `KRONOS_WEATHER_LAT/LON/PLACE`, `KRONOS_GOLD_CITY`).
- **Checks:** `kronos check` (config, jobs, writable folders, token, personal values, Natlas plugin, jobs.md/runs.md); `kronos natlas-plugin` prints the plugin; `tools/check-public.sh` (CI) blocks tracked secrets, host paths, tokens and the words in your gitignored `.public-deny`; CI checks VERSION ↔ CHANGELOG.
- Scheduler: run requests (`Submit`), run hooks with a per-run log tail and ok/skip/fail outcome.

## Before 1.2.5

| Version | Change |
|---|---|
| 1.0 | Taskmaster port; outbox; calendar_sync; health site nss theme |
| 1.1.0 | Pulse (pulse_watch, pulse_rollup, briefing block) |
| 1.1.1 | Pulse test tooling: pulse-fixture, `--now`, `--rahi-path` |
| 1.1.2 | Monitors (watch_rewards, watch_gold, watch_domains), `skip_if_busy` |
| 1.2.1 | Modules (Pulse jobs moved into `internal/pulse`), health site via `.env KRONOS_HEALTH_SITE`, schedule plan, docs folded in here |
| 1.2.2 | Kshan replaces RahiOS: module `internal/kshan` (kshan_weather from Kshan's location.md with a skip rule, kshan_events), `Ctx.Reason`, phone paths as config (`daily_logs`, `phone_inbox`, `kshan_events` + `_old` fallbacks), Pulse files → `paths.pulse`, notify channel `kshan`, `run_at_start`, `--sandbox` |
| 1.2.3 | `watch_gold`: cleartax answered HTTP 410 (and its page was stale), so sources are now a list tried in order (Angel One, Groww, cleartax); pattern accepts "22K" and "22 karat"; `source` stored, a site change is not a price alert |
| 1.2.4 | Module `internal/backup` (`notes_backup`, replaces the old notesctl tar backup and the interim script job; `.env KRONOS_BACKUP` → `/data/backups`); `${KRONOS_*}` values in kronos.yml from .env, so the weather fallback place and the gold city left the repo (`KRONOS_WEATHER_LAT/LON/PLACE`, `KRONOS_GOLD_CITY`; no built-in place or city; weather `timezone` default `auto`); kronos.yml.example in run order, `kshan_events` :15/:45 → :17/:47 (no shared minutes but 05:40); data races fixed (scheduler `next`, command output writer; calendar test zone); tests use neutral places; image adds `tzdata` for script jobs |
