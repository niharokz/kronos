# Kronos — Architecture (internal)

> Complete reference for the code: every file, job, data contract and rule, and (§14) every function.
> Share this file (plus only the files being changed) instead of the full source.
> Contains no secret values, host paths or personal places. Last reviewed: 2026-12-26 (v1.2.10: `server_backup`).

---

## 1. Context

Kronos is the time-driven half of the Nimory homelab: nightly maintenance of the notes vault's data files, the agenda, the morning briefing, a backup, a check of the vault, a weekly digest of failed jobs, the phone's weather and events, and a few web monitors. It replaced **Taskmaster** (Python) with a 1:1 port in Go — same job names, rules, order and log messages (see §11).

| Project | Role | Shares with Kronos |
|---|---|---|
| **Omnimo** (Go) | Telegram bot + AI (Nimo) — the only Telegram sender | `event.md`, the **outbox** folder |
| **Natlas** (Go) | Web UI for the data files; its "Kronos" tab shows every job and starts runs | `event.md`, `subscription.md`, `calendar(-local).md`, `location.md`, **`data/kronos/`** (§6.12) |
| **Arthik** | Finance app | `data/finance/inbox/kronos.md` (Kronos writes, Arthik reads) |
| **Kshan** (Android) | Widget app — daily logs, event drafts, places; shows the inbox and weather | `logs/kshan/` (Kshan writes `daily/`, `events.md`, `weather/location.md`; Kronos writes `weather/weather.md`, `inbox/`), `data/location.md` |
| **Kronos** (Go) | Scheduler | — |

Kronos never talks to Telegram or any AI and has no network port. It writes outbox files (Omnimo sends them) and talks to Natlas only through two files.

Host: a small Debian box with Docker Compose. Repo: `gitlab.com/niharokz/kronos`, deployed from a clone. Every host-specific or personal value (folders, UID, time zone, home place, city) is in the gitignored `.env`; `kronos.yml` uses container paths only and reads personal values as `${KRONOS_…}`.

---

## 2. Modules

Kronos is a small core plus four job modules and one integration. A module is one Go package that registers its own jobs in `init()`; `cmd/kronos/main.go` imports each one (`_ "…/internal/<module>"`). Modules never import each other, except `jobs → kshan` (vault_check uses its parsers) and `jobs → natlas` (weekly_digest uses `Redact`).

| Module | Package | Jobs | Data | External calls |
|---|---|---|---|---|
| **Vault jobs** | `internal/jobs` | `restarted`, `inbox_archive`, `event_archive`, `subscription_update`, `arthik_subscriptions`, `event_update`, `calendar_sync`, `daily_update`, `archive_rollover`, `vault_check`, `nimo_briefing`, `weekly_digest` | `data/`, `inbox/`, `archive/`; reads `logs/kronos/` | Google Calendar API only |
| **Backup** | `internal/backup` | `notes_backup`, `server_backup` | reads the vault and `/backup` (read-only), writes `/data/backups` and `/data/server-backups` | none |
| **Kshan** | `internal/kshan` | `kshan_weather`, `kshan_events` | `logs/kshan/weather/`, `logs/kshan/events.md` → `data/event.md` | api.open-meteo.com |
| **Monitors** | `internal/watch` | `watch_rewards`, `watch_gold`, `watch_domains` | `logs/watch` | the watched sites |
| **Natlas bridge** (not jobs) | `internal/natlas` + `integrations/natlas` | — | `data/kronos/jobs.md`, `runs.md`, `plugin.yml`; `logs/kronos/natlas_runs.json`, `runs_YYYYMM.md` | none |

Core (shared by all): `config`, `scheduler`, `job`, `store`, `dates`, `outbox`, `state`.

Remove a module: delete its folder, its import in `main.go` (and `registry_test.go`), its jobs in `kronos.yml.example`/`kronos.yml`. Nothing else refers to it.

---

## 3. Files

```
VERSION                      X.Y.Z — the one version (binary `kronos version`, jobs.md `kronos:`)
CHANGELOG.md                 changes per version (the checks want a section for VERSION)
.env.example                 template for .env: NOTE_PATH, KRONOS_BACKUP, PUID, PGID, TZ, KRONOS_LAT/LON/PLACE, KRONOS_CITY, KRONOS_SERVER_BACKUP, KRONOS_SAVE_DOCKER/STATE, KRONOS_BACKUP_PASSWORD (empty)
compose.yml                  one service `kronos`, image kronos:local, no ports; mounts, hardening; host values from .env
Dockerfile                   golang:1.27-alpine build (vet + test + build, version from VERSION) → alpine:3.20 + ca-certificates + tzdata, USER 1000
kronos.yml.example           every job in run order with title, group, Natlas mode, every option default (copy to kronos.yml, gitignored)
.gitignore / .dockerignore   secrets, personal config, .public-deny, patches, build output, editor clutter
.gitattributes               LF line endings in the repo
LICENSE                      MIT
README.md                    public user guide
ARCHITECTURE.md              this file
config/.gitkeep              ./config is mounted at /app/config (token.json, credentials.json — gitignored)
scripts/disk_check.sh.example  example script job (command:)
tools/check-public.sh        fails on tracked secrets/config, host paths, keys, tokens, words in .public-deny

integrations/natlas/
  plugin.yml                 the Natlas "Kronos" tab (Natlas 1.0.4 `view: jobs`): jobs (read-only) + runs; Kronos copies it to data/kronos/
  CONTRACT.md                jobs.md and runs.md field by field, status flow, refusals, write rules
  embed.go                   PluginYML (embedded for `kronos check` / `kronos natlas-plugin`)

cmd/kronos/
  main.go                    CLI: serve | run <job> [--dry-run] [--now] | list [-v] | next [n] | health | check | jobs | natlas-plugin | notify | version
  check.go                   kronos check: config, jobs, writable folders, token, personal values, plugin.yml, jobs.md/runs.md
  main_test.go               test flags (--now rules)

internal/config/
  config.go                  kronos.yml → Config{Paths (absolute; relative → under vault), Settings, Natlas, Jobs (ordered)}; defaultPaths;
                             ${KRONOS_*} expansion; unknown keys rejected; Job{Name, Schedule, Title, Group, Description, Natlas, Enabled,
                             Timeout, CatchUp, SkipIfBusy, RunAtStart, Watch, Command, Options}; NatlasMode, DisplayTitle, ParseHold
  config_test.go             parsing, defaults, unknown keys, env expansion, relative paths, natlas block

internal/scheduler/
  scheduler.go               kinds (cron/@startup/@daemon/@manual), queue + one worker, catch-up, skip_if_busy, run_at_start,
                             file watches, daemons, shutdown; Submit/Busy/NextRun/Scheduled (Natlas); Hooks (Ready, JobStarted, JobFinished)
  run.go                     Execute/ExecuteWith (Options{DryRun, Now, Reason}): timeout, panic recovery,
                             command jobs (env, exit code, stderr tail); Alert (FAIL → outbox alert)
  tail.go                    Tail: the last 40 log lines of one run + its outcome (ok/skip/fail, summary)
  scheduler_test.go          outcomes, command env, bad jobs, catch-up order, Prev, watch debounce, put off while a file changes, own writes, change during another job, skip_if_busy, run_at_start, Submit/hooks, Tail

internal/job/
  job.go                     Register/Lookup/Names; Ctx{Now, Today, DryRun, Reason, Cfg, Job, Log, Out}:
                             Path/OptionalPath/VaultFile, options, Notify, PhoneInbox, WriteFile/AppendFile/Move/Remove/MkdirAll (dry-run aware)
  log.go                     Logger: "[ts] [LEVEL] [job] msg" to stdout + logs/kronos/kronos_YYYYMM.log
  diff.go                    unified-style diff printed by dry runs

internal/store/
  yaml.go                    records engine on yaml.Node: LoadMapping/ParseMapping/LoadRecords/RecordList/RecordsYAML/Encode,
                             Get/Set/Delete/Has, Str/Date/Quoted/Seq/Int, Field/Scalar/IsNull, DateOf/IntOf/Equals/Truthy/Copy
  pyyaml.go                  PyYAML-safe values: Text (quotes what YAML 1.1 would misread), Number, Bool, Lines (literal block), PyImplicit
  pystr.go                   Python-equal text: PyStr/PyRepr/PyFloat/PyHTMLEscape
  files.go                   AtomicWrite(Perm) (tmp + fsync + rename), UniquePath (name_1.md …), Excluded (exclude: patterns)
  store_test.go, pyyaml_test.go

internal/dates/              Today/Format/ParseISO/ParseTimestamp, AddMonths/AddYears (anchor), Rule, Advance/RollForward, AnchorDay
internal/outbox/             Write(dir, source, kind, title, text): producer side of Omnimo's outbox contract (§8)
internal/state/              state.json: Load, Record(last_run, status, last_ok, last_error, duration)

internal/jobs/               module "vault jobs" — one file per job (+ its _test.go)
  doc.go                     package rules (how to add/remove a job)
  helpers.go                 shared by event/subscription jobs: pyGet, isOneTime/isActive, rule anchors, slugify, file checks
  restarted.go               @startup notice after a host reboot: uptime, RAM
  inbox_archive.go           old inbox files → archive/
  event_archive.go           closed one-time events → event.md.bck
  subscription_update.go     roll due dates, due-today → pending event
  arthik_subscriptions.go    due subscriptions → Arthik drafts (kronos.md)
  event_update.go            overdue/recurring/purge/sort of event.md
  calendar_sync.go           Google Calendar → calendar.md (OAuth refresh, categories)
  daily_update.go            agenda → inbox/daily.md (events, subscriptions, calendar.md, calendar-local.md)
  archive_rollover.go        archive files → archive/<year-1>/ (1 Jan)
  nimo_briefing.go           daily.md → outbox briefing
  vault_check.go             conflict copies, broken or missing data files → notice + phone card (§6.8)
  weekly_digest.go           failed runs of the last 7 days, from the monthly logs → notice (§6.13)
  jobs_test.go               shared test helpers (TestMain fixes the zone; testCtx, put, eventByID)
  registry_test.go           registered jobs (all modules) == jobs in kronos.yml.example; the 19 jobs, their schedules and groups

internal/backup/             module "backup" (§6.11): doc.go, backup.go (notes_backup), server.go and server_docs.go (server_backup), backup_test.go, server_test.go

internal/natlas/             the Natlas bridge (§6.12)
  doc.go                     file roles and the write rules
  contract.go                field lists, statuses, ValidatePlugin
  schedule.go                Human: cron → words (jobs.md and `kronos list`)
  redact.go                  Redact / RedactAll
  bridge.go                  Bridge (scheduler.Hooks): New, seed, Ready, JobStarted, JobFinished, Loop, saveOwn, alert
  jobs.go                    writeJobs, jobRecord, previousJobs, removeConflicts
  runs.go                    process, decide, submit, held, applyResult, trim, appendHistory, mergeConflicts, parseStamp, readFile
  bridge_test.go             round trip, every refusal, busy/limits, hold, parse failure, re-apply after overwrite, trim, conflicts, restart, jobs.md writes, Human, Redact
  contract_test.go           shipped plugin.yml matches the contract; mistakes are caught

internal/kshan/              module "kshan" (§6.10): weather.go, events.go, when.go (+ testdata/)
internal/watch/              module "monitors" (§6.9): watch.go, client.go, rewards.go, gold.go, domains.go
```

Dependencies: `gopkg.in/yaml.v3` (via its GitHub mirror — `replace` in go.mod), `github.com/robfig/cron/v3`. Google, the monitors and open-meteo use plain `net/http` (no SDKs, no HTML parser).

---

## 4. Deployment

| Item | Value |
|---|---|
| Image | `kronos:local`, multi-stage: `golang:1.27-alpine` (runs `go vet` + `go test`) → `alpine:3.20` + `ca-certificates` + `tzdata`; static binary `/app/kronos` (~8 MB), on `PATH`; version from `VERSION` |
| Command | `kronos serve` |
| User / hardening | `.env` `PUID:PGID` (image default `USER 1000:1000`), `init: true`, `read_only: true` + tmpfs `/tmp` (16 MB), `cap_drop: [ALL]`, `no-new-privileges`, `pids_limit: 256`, `mem_limit: 256m`, `stop_grace_period: 1m` |
| TZ | `.env` `TZ` (default UTC); zone data compiled in (`time/tzdata`) |
| Volumes | `$NOTE_PATH → /data/notes` · `$KRONOS_BACKUP → /data/backups` · `./kronos.yml → /app/kronos.yml:ro` · `./config → /app/config` (rw: token refresh) · `./scripts → /app/scripts:ro` |
| Network | default bridge, **no ports**. Outbound: `www.googleapis.com`, `oauth2.googleapis.com` (calendar_sync); `api.open-meteo.com` (kshan_weather); `rewards.bing.com`, `www.angelone.in`, `groww.in`, `cleartax.in`, `domainoffer.net`, `tld-list.com` (monitors, or your `options.url`) |
| `.env` | gitignored; may be a symlink to a shared homelab `.env`. Read by compose: `NOTE_PATH` (often `${DATA_PATH}/notes`), `KRONOS_BACKUP` (mounts; compose refuses to start without them), `PUID`, `PGID`, `TZ`, `KRONOS_LAT`, `KRONOS_LON`, `KRONOS_PLACE`, `KRONOS_CITY`. Only `TZ` and those four `KRONOS_*` values enter the container (`environment:`); kronos.yml reads them as `${KRONOS_…}`. Template: `.env.example` |
| Secrets | none in env or repo. Google OAuth: `./config/token.json` (0600, refreshed in place) + `credentials.json` (only to regenerate the token) — both gitignored and dockerignored |
| Public check | `tools/check-public.sh` (CI): tracked `.env`/`kronos.yml`/`config/`/keys/tokens, host paths (`/home/…`, `/Users/…`, `X:\…`), private keys, token shapes, OAuth secrets, and every word in the gitignored `.public-deny` (your city, coordinates, domains) |
| Logs | stdout (json-file 10 MB × 3) + `logs/kronos/kronos_YYYYMM.log` |
| State | `logs/kronos/state.json`; Natlas requests `logs/kronos/natlas_runs.json`; trimmed runs `logs/kronos/runs_YYYYMM.md` |

Rebuild after code changes (`docker compose up -d --build`); **restart after `kronos.yml` changes** (`docker compose restart kronos`); nothing for a new script. `.env` changes need `docker compose up -d`. Before a restart: `docker exec kronos kronos check`.

Nothing runs on GitLab. The checks before a version goes live (relay-check, on the maintainer's server): `gofmt -l` empty, `go mod verify`, `go vet`, `go test`, a CHANGELOG section for `VERSION`, `tools/check-public.sh`, build. Config parsing rejects unknown keys at the top level, under `settings:`, under `natlas:` and inside a job (`paths:` and `options:` stay free-form).

### Default paths (`config.defaultPaths`; kronos.yml `paths:` overrides; relative = under `vault`)

| Key | Default | Used by |
|---|---|---|
| `vault` | `/data/notes` (absolute, required) | every relative path; relative file options (`kshan_weather.location_file` …) |
| `backups` | `/data/backups` | notes_backup (`.env KRONOS_BACKUP`) |
| `server`, `server_backups` | `/backup`, `/data/server-backups` | server_backup (`.env KRONOS_SAVE_*`, `KRONOS_SERVER_BACKUP`) |
| `google_token` | `/app/config/token.json` | calendar_sync |
| `logs`, `state` | `logs/kronos`, `logs/kronos/state.json` | logger; scheduler (catch-up, health); natlas_runs.json and runs_YYYYMM.md live in logs |
| `outbox` | `data/outbox` | Notify / alerts (= Omnimo `outbox.dir`) |
| `events`, `event_backup` | `data/event.md`, `data/event.md.bck` | event jobs, subscription_update, daily_update, kshan_events |
| `subscriptions` | `data/subscription.md` | subscription jobs, daily_update |
| `calendar`, `calendar_local` | `data/calendar.md`, `data/calendar-local.md` | calendar_sync (writes calendar.md); daily_update (reads both) |
| `inbox`, `archive`, `daily` | `inbox`, `archive`, `inbox/daily.md` | inbox jobs, agenda, briefing |
| `finance_inbox` | `data/finance/inbox` | arthik_subscriptions |
| `natlas` | `data/kronos` | jobs.md, runs.md, plugin.yml (§6.12) |
| `phone_inbox`, `kshan_events` | `logs/kshan/inbox`, `logs/kshan/events.md` | monitors and vault_check (phone inbox), kshan_events |
| `watch` | `logs/watch` | monitors |
| `kshan_events_old` | not set (RahiOS fallback, read only when set) | kshan_events |

Every path is also exported to command jobs as `KRONOS_<KEY>`.

---

## 5. Scheduler

- **Kinds**: 5-field cron (robfig `ParseStandard`, local TZ) · `@startup` · `@daemon` · `@manual`. Invalid schedule or unknown job (no Go registration and no `command:`) → `FAIL` + alert at load, job skipped, others run.
- **Queue**: one worker, strictly sequential. `busy` flag = never queued twice. Cron `next` is cleared on enqueue and recomputed from *finish* time (overruns skip slots); `next` is only read and written under the scheduler lock. Jobs due in the same tick queue in `kronos.yml` order.
- **Startup order**: `@startup` jobs (config order) → run_at_start jobs → catch-ups (slot order) → `Hooks.Ready()` → normal schedule.
- **Run reason**: `Ctx.Reason` = `""` schedule, `start`, `changed: <file>`, `catch-up for …`, `natlas`, `natlas dry run`; `kronos run` = `manual`.
- **Requests** (`Submit(name, dry, ticket)`, used by the Natlas bridge): queues one run now; `ErrBusy` if the job is running or queued, `ErrNotAJob` for @startup/@daemon, `ErrUnknown` if not loaded. A dry request runs like `kronos run --dry-run`: no log file, no state, no alert. A real one records state and alerts like a scheduled run.
- **Hooks** (`SetHooks`): `Ready()` once the schedule is known; `JobStarted(Info)` and `JobFinished(Info)` around every run, the latter after the job's next slot is computed. `Info{Job, Reason, DryRun, Ticket, Started, Duration, Err, Status ok|skip|fail, Summary, Tail}`; `Tail` = the last 40 lines of that run's log (a `Tail` writer beside stdout); status `skip` when the job logged SKIP and no OK of its own.
- **Skip if busy**: a cron job with `skip_if_busy: true` that comes due while a job runs or waits is not queued (`watch_rewards`).
- **Catch-up**: cron jobs with `catch_up` (default true) and a state entry: if the latest slot within `catch_up_hours` (48) is after `last_run`, run once. No state entry → no catch-up. A failed run counts as a run.
- **Watch**: every tick, stat watched files or folders (size + mtime). Change → pending; unchanged ≥ one tick → enqueue (`changed: <file>`). After any run of that job its signatures refresh (own writes never re-trigger). A queued run (not a Natlas request) whose watched file changed while it waited, or less than a tick ago, is put off: the watch queues it again once the file is quiet. With `tick_seconds: 10` that is the 10 s rule of `kshan_events`; a change during another job is queued and runs after it (one worker).
- **Timeouts**: job `timeout` or `settings.timeout_seconds` (900). Go job: `Timed out … abandoned` (goroutine may finish; long jobs such as notes_backup stop at the context). Command: SIGTERM, kill after 10 s.
- **Panics** in Go jobs → `crashed: <value>` + stack to stdout.
- **Daemons**: own goroutine/process; exit → retry after 30 s, give up after 5 crashes (alert).
- **Shutdown**: SIGTERM → stop queueing → running job finishes → stop daemons → exit 0.
- **Alerts**: every `FAIL` of a real run → `outbox.Write(alert, title=<job>, text=<error>)`; `settings.alerts: false` disables. `kronos run` never alerts.
- **Command jobs**: `exec` with container env + `KRONOS_<PATHKEY>` + `KRONOS_JOB`, `KRONOS_CONFIG`, `KRONOS_DRY_RUN=0|1`. stdout/stderr → container stdout and the run's tail (one locked writer). Non-zero exit → `Exited with code N` + last 5 stderr lines.
- **Manual runs** (`kronos run <job>`): `--dry-run`, `--now 'YYYY-MM-DD HH:MM'` (needs `--dry-run`). Dry runs don't record state.

---

## 6. Jobs and schedule

### 6.0 Job catalogue

`title`, `group` and `description` are set in kronos.yml and shown in Natlas; "Natlas" is the default mode (`run` = Run + Dry run, `dry` = Dry run only, `off`).

| Job | Group | When | What it does | Changes | Natlas |
|---|---|---|---|---|---|
| `restarted` — Kronos started | start | at start | Telegram notice with uptime and RAM, only when the host has been up < 10 min (a reboot, not a container restart) | outbox | off |
| `inbox_archive` — Archive old inbox files | nightly | 02:15 | Inbox files untouched for 30 days → `archive/` (never overwriting) | **moves** files | dry |
| `event_archive` — Archive closed events | nightly | 02:25 | Closed one-time events older than 30 days → `event.md.bck` | **moves** records | dry |
| `subscription_update` — Subscription due dates | nightly | 02:35 | Overdue due dates roll forward by their cycle; due today → pending event | `subscription.md`, `event.md` | run |
| `arthik_subscriptions` — Subscriptions to Arthik | nightly | 02:45 | Subscriptions that fell due → expense drafts in Arthik's inbox | **drops** drafts > 60 days | dry |
| `event_update` — Event update | nightly | 02:55 | Overdue → pending today; recurring → next date; closed recurring reopened; sorts | **purges** closed one-time events > 365 days | dry |
| `calendar_sync` — Google Calendar sync | nightly | 03:15, 13:15 | Every visible Google Calendar → `calendar.md`, 7 days back to 365 ahead | `calendar.md` (rewritten), token | run |
| `daily_update` — Daily agenda | nightly | 03:35 | Agenda (overdue / today / 7 days) from events, subscriptions, `calendar.md`, `calendar-local.md` | `inbox/daily.md` | run |
| `archive_rollover` — Yearly archive rollover | nightly | 1 Jan 03:45 | Loose archive files → `archive/<last year>/` | **moves** files | off |
| `notes_backup` — Notes backup | nightly | 03:55 | Whole vault → `notes_YYYYMMDD_HHMMSS.tar.gz`, read back before kept | **deletes** archives > 30 days (after a good backup) | run |
| `vault_check` — Vault check | nightly | 03:58 | Conflict copies, broken or missing data files → one notice + one phone card, names only | outbox, phone inbox (no vault data) | run |
| `server_backup` — Server backup | nightly | 04:01 | `.env` files, passwords, keys, small settings → `server_….tar.gz.age`, locked, opened once before kept | **deletes** archives > 30 days; outbox when the list of gaps changes | run |
| `nimo_briefing` — Morning briefing | morning | 05:40 | Agenda → Omnimo briefing on Telegram | outbox | run |
| `weekly_digest` — Weekly digest | monitors | Sunday 09:15 | Failed runs of the last 7 days, by job → one notice | outbox (no vault data) | run |
| `watch_rewards` — Microsoft Rewards | monitors | 09:40, 15:40, 21:40 | New items / points changes in the public Rewards (India) catalog | `logs/watch`, outbox | run |
| `watch_gold` — Gold rate | monitors | 11:15 | Gold rate per gram for `KRONOS_CITY` | `logs/watch`, outbox, phone inbox | run |
| `watch_domains` — Domain prices | monitors | Monday 11:35 | Cheapest registrar per TLD (transfer + 1st renewal) | `logs/watch`, outbox, phone inbox | run |
| `kshan_events` — Phone event drafts | phone | on change, :17 hourly | Kshan `e …` drafts → events in `event.md` | `event.md` (adds only) | run |
| `kshan_weather` — Phone weather | phone | :20 hourly 05:20–23:20, at start, on change | Phone's location → open-meteo → `weather.md` for Kshan's Clock widget | `logs/kshan/weather/weather.md` | run |

### 6.1 Schedule plan (container time, .env TZ)

One worker runs jobs one at a time, so overlaps only queue; the plan keeps every slot free anyway. kronos.yml.example lists the jobs in run order: start, the day's jobs by time, then the hourly lanes. **No two jobs share a minute.** Lanes: **:17** `kshan_events` (+ on change), **:20** `kshan_weather` (05:20–23:20, + on change). Daily jobs use other minutes, 10 min or more apart, in dependency order; only `vault_check` and `server_backup` follow the backup after 3 min each and wait for it in the queue:

| Time | Job | Why there |
|---|---|---|
| start | `restarted` (+ `kshan_weather`) | — |
| 02:15 | `inbox_archive` | |
| 02:25 | `event_archive` | backup before event changes |
| 02:35 | `subscription_update` | creates today's `sub-…` events |
| 02:45 | `arthik_subscriptions` | reads those events |
| 02:55 | `event_update` | after both event writers |
| 03:15, 13:15 | `calendar_sync` | network; before the agenda, and once more by day |
| 03:35 | `daily_update` | after events, subscriptions, calendar |
| 03:45 1 Jan | `archive_rollover` | |
| 03:55 | `notes_backup` | after every vault job |
| 03:58 | `vault_check` | after the backup (same queue, so never beside it) |
| 04:01 | `server_backup` | last night job, before requests are taken again at 04:05 |
| 05:40 | `nimo_briefing` | after daily_update |
| Sunday 09:15 | `weekly_digest` | after the night's jobs, before the monitors |
| 09:40, 15:40, 21:40 | `watch_rewards` (skip if busy) | three looks a day are enough |
| 11:15 | `watch_gold` | after the day's rate is published |
| Monday 11:35 | `watch_domains` | |

### 6.2 What each job reads and writes

Paths relative to the vault.

| Job | Reads | Writes | Options (default) |
|---|---|---|---|
| `restarted` | `/proc/uptime`, `/proc/meminfo` | outbox notice (after a reboot) | `label` (Nimory) |
| `inbox_archive` | `inbox/*` by mtime | `archive/` via `UniquePath` | `archive_after_days` (30), `exclude` ([note.md, guide.md]) |
| `event_archive` | `event.md`, `event.md.bck` | backup first, then `event.md` | `archive_after_days` (30) |
| `subscription_update` | `subscription.md`, `event.md` | both | — |
| `arthik_subscriptions` | `subscription.md`, `event.md`, `data/finance/inbox/kronos.md` | `data/finance/inbox/kronos.md` | `max_catch_up_days` (3), `keep_days` (60) |
| `event_update` | `event.md` | `event.md` | `purge_after_days` (365) |
| `calendar_sync` | Calendar API, `config/token.json` | `calendar.md` (+ token on refresh, 0600) | `past_days` (7), `ahead_days` (365), `exclude` ([]), `categories` ({}) |
| `daily_update` | events, subscriptions, `calendar.md`, `calendar-local.md` | `inbox/daily.md` | `upcoming_days` (7) |
| `archive_rollover` | `archive/*` | `archive/<year-1>/` | — |
| `notes_backup` | the whole vault | `<backups>/<prefix>_YYYYMMDD_HHMMSS.tar.gz` (0600), deletes its own old archives | `prefix` (notes), `keep_days` (30), `exclude` ([]) |
| `server_backup` | `paths.server` (read-only), `KRONOS_BACKUP_PASSWORD`, `logs/kronos/server_backup_missing.txt` | `<server_backups>/<prefix>_YYYYMMDD_HHMMSS.tar.gz.age` (0600), `HOW-TO-OPEN.md`, the missing list, outbox notice; deletes its own old archives | `prefix` (server), `keep_days` (30), `include` (["*"]), `exclude` ([]), `max_file_kb` (300), `max_kb` (1024) |
| `vault_check` | every folder (names), the files in §6.8 | outbox notice + phone inbox card when something is wrong | `exclude` ([]; kronos.yml.example: [.trash]), `notify` ([telegram, phone]), `location_file` (data/location.md) |
| `nimo_briefing` | `inbox/daily.md` | outbox briefing | — |
| `weekly_digest` | `logs/kronos/kronos_YYYYMM.log` (one or two months) | outbox notice | — |
| `kshan_weather` | `logs/kshan/weather/location.md`, api.open-meteo.com | `logs/kshan/weather/weather.md` | `location_file`, `weather_file`, `hours` (6), `every` (60), `lat`/`lon`/`place` (`${KRONOS_LAT}` …), `timezone` (auto), `fail_hours` (6), `url` |
| `kshan_events` | `logs/kshan/events.md`, `event.md`, `event.md.bck` | `event.md` (new drafts only) | `max_age_days` (30) |
| `watch_rewards` | rewards.bing.com/redeem/in (+ /shop, /donate, /win) | `logs/watch/rewards.yml`, outbox on change | `market`, `pages`, `notify_price` (true), `notify_removed` (false), `notify` ([telegram]) |
| `watch_gold` | Angel One → Groww → cleartax `…{city}` pages | `logs/watch/gold.yml`, outbox + phone inbox on change | `city` (`${KRONOS_CITY}`, required), `karat` (22), `urls`, `url`, `pattern`, `notify` |
| `watch_domains` | domainoffer.net, tld-list.com | `logs/watch/domains.yml`, outbox + phone inbox on change | `tlds` ([ar]), `rank_by` (total), `top` (1), `sources`, `max_pages` (5), `notify` |

### 6.3 Records engine

All vault data files are handled as `yaml.Node` trees, not structs:

- Unknown fields survive in place; new fields append at the end (Python dict semantics).
- Scalar styles/quoting survive; collections are block style.
- Dates Kronos writes are single-quoted `'2026-10-06'`.
- Python value semantics: `Equals` matches string values only; `Truthy` = Python truthiness; `DateOf` accepts unquoted timestamps or strict ISO (`YYYY-MM-DD`/`YYYYMMDD`); text uses `PyStr` (null → `None`, `true` → `True`, `10.50` → `10.5`, lists → `['a', 'b']`).
- Load errors (Taskmaster-identical): `Missing file: <path>` · `Invalid YAML in <name>: …` · `<name>: root must be a YAML mapping` · `<name>: missing '<key>' list` · `<name>: '<key>' must be a list of mappings`. A falsy list (`~`, `[]`, `''`) is empty.
- Save: `updated: <YYYY-MM-DD HH:MM:SS>\n\n` + `{key: records}`, 2-space indent; refuses an empty list. Unreadable files are never treated as empty, so a YAML typo can never cause a wipe.

### 6.4 `event.md` (shared with Omnimo + Natlas)

```yaml
updated: <ts>
events:
  - id: <unique>              # auto: sub-<slug(name)>-<YYYY-MM-DD>
    title: <str>
    date: '<YYYY-MM-DD>'
    status: open | pending | closed
    frequency: none | daily | weekly | monthly | quarterly | yearly   # also "N days|weeks|months|years"
    priority: high | medium | low
    last_done: '<YYYY-MM-DD>'  # set on recurring reopen
    anchor_day: 29..31         # Kronos-only, see below
```

`event_update`, in order: normalise legacy (`once` → `none`, `normal` → `medium`) → validate (warn only) → one-time active past → today + pending → recurring active past → roll forward to ≥ today → recurring closed → advance ≥ 1 step then roll to ≥ today, `last_done` = old date, open → purge closed one-time older than 365 d → stable sort (active first, date, priority; unparseable date last; unknown priority 99).

`event_archive`: closed + one-time + date < today − 30 → `event.md.bck` (dedupe by id), skip if nothing, refuse if it would empty `event.md`.

**Anchor day.** Month/year rules step with an anchor: `AddMonths(d, n, anchor)` = target month, day `min(anchor, days_in_month)`. Anchor = stored `anchor_day` if the date still matches it, else the current day. After a move: store `anchor_day` if ≥ 29, delete otherwise. 31 Jan → 28 Feb → 31 Mar; 29 Feb → 28 Feb → 29 Feb (leap). Applies to events and subscriptions; Natlas and Omnimo must preserve the field.

### 6.5 `subscription.md` and Arthik

```yaml
subscriptions:
  - name: <str>
    status: active | cancelled
    next_due_date: '<YYYY-MM-DD>'
    cycle: <rule>
    anchor_day: 29..31        # optional, automatic
    # other keys preserved (amount, account, category …)
```
`subscription_update`: active + overdue → roll forward (unknown cycle → WARN); then due == today → pending event `sub-<slug>-<date>` in `event.md` (idempotent). `event.md` unusable → WARN, subscriptions still saved. Legacy `active:`/`cancelled:` lists are read and written back as `subscriptions:`. Sort: active first, then due date.

`arthik_subscriptions` writes `data/finance/inbox/kronos.md` (only Kronos writes it; Arthik only reads it):

```yaml
updated: <ts>

last_run: '<YYYY-MM-DD>'
drafts:
  - id: sub-<slug(name)>-<YYYY-MM-DD>   # = the due event's id
    source: subscription
    date: '<YYYY-MM-DD>'
    title: <subscription name>
    type: expense
    amount: <from subscription.md>
    account: <from subscription.md>
    category: <from subscription.md>
    notes: Subscription · <cycle>
```
Drafted when its `sub-…` event is dated after `last_run` and up to today, or its `next_due_date` is today. First run: today only; catch-up ≤ `max_catch_up_days`. Drafts older than `keep_days` dropped. Empty list → `drafts: []`.

### 6.6 `calendar.md`, agenda and briefing

```yaml
type: calendar
version: 1
last_sync: '<YYYY-MM-DD>'
events:                        # sorted by date, time ('' first), title
  - id: <Google event id>      # per repeat (singleEvents=true)
    title: <summary | (no title)>
    date: '<YYYY-MM-DD>'
    end: '<YYYY-MM-DD>'        # multi-day only; last day, inclusive
    time: '<HH:MM>'            # timed only; container TZ
    category: <tag>            # birthday | anniversary | holiday | festival | reservation | out_of_office | focus_time | working_location | event | options.categories
    calendar: <calendar name>
    location: <str>            # when set
```
Calendars: `calendarList` (hidden skipped) minus `exclude` (name or id). Category: `eventType` birthday (+ anniversary), holiday calendar (`#holiday@`; description starting `Observance` → festival), `fromGmail` → reservation, outOfOffice/focusTime/workingLocation, else event; `options.categories` (calendar → tag) overrides. Window: today − `past_days` … + `ahead_days`. Cancelled dropped. Rewritten in full. Any calendar failing or 0 events → FAIL, file kept. Token refreshed when missing/expired (4 min margin) via `token_uri` + refresh token; written back atomically 0600 (not in dry runs); `invalid_grant` → hint to regenerate.

`inbox/daily.md` (from events, subscriptions, `calendar.md` and `calendar-local.md` — your own entries, same fields `{id, title, date, time?, end?, category, location?}`, missing file = none): `# Overdue` / `# Due Today` / `# Upcoming` (7 d), sorted, blank line between. Prefixes `EVENT:` · `SUBSCRIPTION-` · calendar entries by category in capitals (`BIRTHDAY-`, `HOLIDAY-`, `FESTIVAL-` …; `event` → `CALENDAR-`; `'s birthday` dropped; timed entries get ` HH:MM`). Pending events are always overdue. A calendar entry is *today* from `date` to `end`. Broken source → agenda written anyway, then FAIL (`Agenda incomplete – unreadable: <files>`).

`nimo_briefing`: `daily.md` as an outbox `briefing` (Omnimo adds Nimo's commentary).

### 6.7 Health site (retired in 1.2.5)

`health_website` (health.md → a public static page) was removed: the HealthWealth app replaces the Natlas health page and the public health site. `health.md` is no longer read by Kronos; the `KRONOS_HEALTH_SITE` mount is gone.

### 6.8 Vault check (`internal/jobs/vault_check.go`)

**`vault_check`** — daily 03:58; the one worker runs it after `notes_backup` however long that takes. It only reads the vault.

1. **Conflict copies:** walks the vault, skips `exclude` folders (glob on the vault path or the name, `store.Excluded`), lists every file named `*.sync-conflict-*`. A folder that cannot be opened counts as unreadable.
2. **Data files**, each with the parser its job uses (excluded folders are skipped here too):

| File | Parser | Missing is a problem when one of these is on |
|---|---|---|
| `event.md` | `store.LoadRecords` | event_archive, event_update, subscription_update, kshan_events |
| `subscription.md` | `loadSubscriptions` | subscription_update, arthik_subscriptions |
| `calendar.md` | `store.LoadMapping` + `RecordList` | calendar_sync (it writes what daily_update reads) |
| `calendar-local.md`, `data/kronos/runs.md` | `store.LoadMapping` + `RecordList` | never |
| `location.md` (`location_file`), `data/bookmark.md` | none: valid YAML only | never |
| `logs/kshan/events.md` | `kshan.CheckDrafts` | never |
| kshan_weather's `location_file` | `kshan.CheckLocation` | never |

3. **Report:** one notice (`telegram`) and one phone card `vault-check-YYYYMMDD` (`phone`), file names only, at most about 3500 bytes, then "… and N more". Parser errors can quote a file, so they are not logged. The run itself is OK: no alert on top. Repeats every night until fixed. Nothing found → no message.

### 6.9 Monitors (`logs/watch/`, package `internal/watch`)

Own package, folder and `paths.watch`; shares only the scheduler, the outbox and the phone inbox. A monitor is `Watcher[T]{Name, Title, Notify, Fetch, Show, Diff, Keep}` registered as `watch_<Name>`; `Run`:

1. `Fetch` → current `T` (+ warnings = a source failed). Error → `failures.yml[name]++`; WARN, and exactly at `fail_after` (3) one FAIL + alert; the next success clears it.
2. **Dry run**: print `Show(cur)` and what would happen; no file, no message, no failure count.
3. No state → store `<watch>/<name>.yml` (`updated`, `data`), send "now watching" + `Show`.
4. Warnings with stored values: `Keep(old, cur)` if defined (rewards: union by SKU), else skip (a partial fetch is never a change).
5. `data` equal (YAML form) → SKIP, file untouched. Else store; `Diff` non-empty → send; empty → stored silently.
6. Channels (`options.notify`): `telegram` → outbox `notice` (title + body, ≤ 3800 chars); `kshan` (old name `rahi` still accepted) → `<phone_inbox>/watch-<name>-YYYYMMDDHHMM.md` (first run `-start`). Defaults: rewards `[telegram]`, gold/domains `[telegram, kshan]`.

HTTP: browser User-Agent, `timeout_s` (30), one retry after 5 s on network error/5xx, 8 MB cap. HTML via regex helpers; tests pin each page shape, `--dry-run` shows layout changes at once.

- **rewards** (`Catalog{items: [{sku, title, points, category, desc}]}`): cards = `<a href=…/redeem/sku/<id>>`; title = img alt, else heading, else text; points = `N pts|points`. 0 pages or 0 items → error. Notifies new items and points changes (removals optional); text-only changes silent.
- **gold** (`Gold{city, karat, per_gram, source}`): each of `urls` (or the one `url`) in order until a page matches `pattern` (with `{karat}`; "22K" or "22 karat") on its text; group 1 → number, the site's host → `source`. Earlier sources that failed are WARN lines; all failing is the usual failed check. Diff `▲/▼ ₹d from ₹old (p%)`; a different `source` than stored is a silent new baseline (sites differ by a few %).
- **domains** (`Domains{rank_by, tlds: {ar: [{registrar, score, transfer, renew, register, link}]}}`): domainoffer `#domain-list` (ICANN-fee column skipped, `Next` → more pages) + tld-list table by header; registrar aliases merged; best quote per registrar; cheapest `top`. A failing source is a WARN; no prices → error.

### 6.10 Kshan (`logs/kshan/`, package `internal/kshan`)

**`kshan_weather`** — at start (`run_at_start`), hourly (:20, 05:20–23:20) and on change of `logs/kshan/weather/location.md` (`watch:`; the scheduler waits until the file is unchanged for a tick, so Syncthing's temp-file writes settle first).

1. **Location:** `location_file` (Kshan is its only writer; Kronos never writes it). YAML `{updated, lat, lon, accuracy_m, place, reason}`, plain or inside `---` frontmatter. Missing → the fallback options `lat`/`lon`/`place` silently; unreadable, or no valid lat/lon → the fallback with a WARN; no `place` → the fallback place (`Home` when none is set). No fallback lat/lon configured (`.env KRONOS_LAT/LON` empty) and no usable location.md → `SKIP`, no request, old file kept, not a failure.
2. **Skip rule:** no network call when `weather_file` exists, is younger than `every` − 10 min (default 50 min) and `location.md` is not newer than it — unless the location's `reason` is `tap`. A dry run always fetches.
3. **Fetch:** GET `<url>?latitude=<lat>&longitude=<lon>&current=temperature_2m,apparent_temperature,weather_code,is_day,relative_humidity_2m&hourly=temperature_2m,weather_code,precipitation_probability&daily=temperature_2m_min,temperature_2m_max,precipitation_probability_max&timezone=<timezone, default auto>&forecast_days=2` (30 s timeout).
4. **Write** `weather_file` atomically, YAML built as nodes:

```yaml
# Kshan weather - written by Kronos (open-meteo). YAML.
updated: '2026-11-12 21:20:00'
place: Sample Town
lat: 10.5
lon: 20.25
now: {temp_c: 22.5, feels_c: 23.0, code: 2, text: Partly cloudy, is_day: false, humidity: 81.0}
today: {min_c: 18.2, max_c: 29.0, rain_pct: 65.0}
next: # the next 6 whole hours after now, nearest first
  - {time: '22:00', temp_c: 21.9, code: 3, rain_pct: 20.0}
```
Numbers to 1 decimal (lat/lon as given, up to 6 decimals), codes as integers, times/dates single-quoted, `null` for a value open-meteo didn't give. `next` = the first `hours` hourly slots after `current.time`. Words: 0 Clear, 1 Mostly clear, 2 Partly cloudy, 3 Cloudy, 45/48 Fog, 51–57 Drizzle, 61–67 Rain, 80–82 Showers, 71–77/85/86 Snow, 95–99 Storm, else `—`.
5. **Log:** one line per run — `<place> (<lat>, <lon>): <temp> °C, <words> – <why>` or `SKIP … weather.md is N min old, location unchanged – <why>`; why = startup / hourly / location changed / manual (from `Ctx.Reason`).
6. **Failures:** keep the old file (WARN) and record `{since, alerted}` in `kshan_weather.fail.yml` next to `state.json`; once failing ≥ `fail_hours` (6) → one FAIL + alert; the next success deletes the mark ("Weather working again"). Dry run: prints the diff, writes nothing, no mark.

**`kshan_events`** — on change of `logs/kshan/events.md` (`watch:`, once the file has been unchanged for 10 s) and hourly at :17 as a backup. It writes only `event.md`, which it does not watch. Reads `paths.kshan_events` (Kshan: `drafts: [{text, created}]`, text like `dentist fri 5pm`) and, if set, `paths.kshan_events_old` (RahiOS: `drafts: [{id, title, date, time, created}]`; no longer set by default); missing file = nothing; unparseable → FAIL, nothing written. Kshan draft → `ParseWhen(text, created day)`: date words `today`, `tomorrow`/`tmrw`, weekdays (`fri` = on/after; `next fri` = after), `14 nov`, `nov 14 2027`, `14th november`, `15/12`, `2026-12-20`; times `5pm`, `5 pm`, `9:30am`, `17:00`, `noon`; linking `on`/`at`/`by` before them dropped; no date → the draft's day; a day/month already past → next year; the rest is the title (first letter capitalised). Id = `kshan-<created YYYYMMDD-HHMMSS>` (no stamp → `kshan-<sha1(text)[:10]>`); RahiOS drafts keep theirs. New ids (not in `event.md` or `event.md.bck`, draft not older than `max_age_days` 30) are appended as `{id, title (+ " HH:MM"), date, status: open, frequency: none, priority: medium}`; `event.md` is saved only when something was added. Kronos never writes the drafts files (Kshan can hide a draft whose `kshan-<created>` id is in `event.md`).

### 6.11 Backup (`/data/backups`, package `internal/backup`)

**`notes_backup`** — daily 03:55, after the vault jobs.

1. **Checks:** `paths.vault` and `paths.backups` must be folders (missing backups folder → FAIL naming `KRONOS_BACKUP`); backups == the vault → FAIL; backups inside the vault → that folder is skipped. `prefix` must be a plain name.
2. **Write:** removes leftover `.<prefix>_*.tar.gz.tmp` (a crash or a killed container), then streams the vault in walk order into `.<name>.tmp` (mode 0600) as gzip over tar: folders, regular files, symlinks (as links); no user/group names. Skipped: `exclude` patterns (glob on the relative path or the base name; a folder match skips the folder), Syncthing partial files (`.syncthing.*.tmp`, `~syncthing~*.tmp`), sockets/pipes/devices. A file deleted while walking → WARN, skipped. A file that shrinks while read → padded to its size (WARN), so the archive stays valid. Any other read error → FAIL naming the file, the .tmp removed. The walk stops when the job's timeout cancels the context.
3. **Verify:** the .tmp is read back fully (gzip checksum, every tar entry, entry count) before the rename; a bad archive is deleted and the run fails.
4. **Retention:** after a good backup, this prefix's `*.tar.gz` older than `keep_days` (mtime) are deleted, never the one just written; other prefixes are never touched.
5. **Log:** `notes_YYYYMMDD_HHMMSS.tar.gz: N files, X MB (Y MB before compression) in Ts; K old removed`. Dry run: counts and the would-be name and deletions, writes nothing.

The file name uses the container's TZ (Go's built-in zone data). Restore: `tar -xzf <file> -C <empty folder>`.

**`server_backup`** — daily 04:01. Kronos gets the source folders read-only below `paths.server`, never a Docker socket.

1. **Checks:** password of at least 7 characters (read from the environment, never an option, never logged, removed from the environment of script jobs; `kronos check` tests it too), target folder there, at least one file found.
2. **Plan:** a first walk counts and tests what can be read, so `README.md` can stand first in the archive. `include` globs one path part per `*`; a plain path that is not there is a gap, a pattern may match nothing.
3. **Write:** tar → gzip → age (passphrase, scrypt 2^16 = 64 MB of memory; age's default needs 256 MB, the container's limit) into a hidden .tmp (0600). A file without permission or over `max_file_kb` is a gap, not a failure. A link that leads outside is a gap unless a file of its target's name is saved (each service's `.env` → the shared one).
4. **Verify:** opened with the password and read back fully, then renamed. Retention as above, `HOW-TO-OPEN.md` written when it changed.
5. **Gaps:** WARN each night; one notice when the list differs from `server_backup_missing.txt` in `paths.logs` (names only), also when all is well again. An archive over `max_kb` counts as a gap.

---

### 6.12 Natlas bridge (`data/kronos/`, package `internal/natlas`)

The Natlas "Kronos" tab: every job with its schedule, last result and log, and Run / Dry run. Files only (contract, field by field: `integrations/natlas/CONTRACT.md`; plugin: `integrations/natlas/plugin.yml`, Natlas 1.0.4's generic `view: jobs`). Active when `natlas.enabled`; started by `kronos serve` (`Bridge` = the scheduler's `Hooks`).

- **plugin.yml** (`writePlugin`, at `Ready`, when `natlas.plugin`): `<paths.natlas>/plugin.yml` kept equal to the embedded `integrations/natlas/plugin.yml` (written only when different). Natlas loads a plugin from `<data_dir>/<id>/plugin.yml` when natlas.yml lists the id, so Natlas needs no copy; the phone gets it through Syncthing.

- **jobs.md** (Kronos only): one record per kronos.yml job — `id, title, group, description, schedule (Human), cron, enabled, natlas_run (may ask: mode ≠ off), natlas_mode (run|dry|off), next_run, last_run, last_status (ok|fail|skip|running|never), last_ok, duration_s, last_error, log_tail (40 lines, redacted), updated`. Seeded at start from `state.json` and the old jobs.md's log tails. Written at start (`Ready`), at each real run's start and end; skipped when only the time would change. Dry runs never change it. Its Syncthing conflict copies are deleted.
- **runs.md** (shared): Natlas adds `{id (slug of the job, -2, -3 …), job, dry_run, status: queued, source: natlas, requested (ISO 8601 with offset)}` plus every Kronos field as null. A request is keyed by `reqKey(id, requested)` (ids come back once old records are gone); the key is also the scheduler ticket. `parseStamp` reads Kronos's and Natlas's time formats. `Loop` checks it every `poll_seconds` (5) and after every run (`process`): new queued records go through `decide` (refusals in CONTRACT.md §4: field rules, source, requested, expiry after `expire_minutes`, unknown/off/start-up job, mode `off`/`dry`, already running or queued, `max_queued`), accepted ones through `submit` (waits inside `hold`, 02:00–04:05, or while the job is busy) to `Scheduler.Submit`. `applyResult` writes `status, note, started, finished, duration_s, summary, log_tail` only where they differ; nothing else in the file is touched.
- **Never losing a request:** `process` re-reads size/mtime just before the rename and starts over if Natlas wrote meanwhile (`retry` → immediate second pass). Kronos keeps every handled request in `logs/kronos/natlas_runs.json` and re-applies its result if a Natlas write restored an old copy. Records only in a `runs.sync-conflict-*.md` copy are merged in (`mergeConflicts`) and the copy deleted after the write.
- **Never wiping:** a runs.md that does not parse is left untouched; one alert (`parseAlerted`) until it parses again.
- **Restart:** a request that was `running` becomes `failed` ("Kronos restarted during the run"); accepted ones that had not started are submitted again.
- **Trim:** more than `keep_runs` (50) records → the oldest finished (by `requested`) are appended to `logs/kronos/runs_YYYYMM.md` and removed. Finished requests no longer in runs.md are forgotten after a day.
- **Redaction** (`Redact`): bearer tokens, `*_token` / `client_secret` / `password` / `api_key` / `secret` / `token` / `authorization` values, `key=`/`token=`/`sig=`/`code=` query values, 32+ character key-like strings → `«redacted»`.
- **Checks:** `kronos check` runs `ValidatePlugin` on the embedded plugin.yml (view `jobs`, file `kronos/runs.md`, a `jobs:` block with list jobs / runs runs, Natlas's default role names and `request: {status: queued, source: natlas}`; collections `jobs` (read-only, `kronos/jobs.md`) and `runs` (writable, `id_from: job`, no defaults but status), only contract fields, no actions) and parses jobs.md/runs.md. The plugin was also loaded with Natlas 1.0.4's own config loader and store when it was built. `kronos natlas-plugin` prints plugin.yml.

### 6.13 Weekly digest (`internal/jobs/weekly_digest.go`)

**`weekly_digest`** — Sundays 09:15; covers the 7 days before `c.Now`. It reads `paths.logs/kronos_YYYYMM.log` because state.json holds only each job's last run.

1. **Files:** the month of the first day and, if different, of today, by exact name (so Syncthing conflict copies are never read), joined into one text: a run may cross midnight at a month end. One that is missing or unreadable → error.
2. **Runs:** a `START` line opens a run of its job. `FAIL` marks it failed (the last one gives the error; a further error keeps it one run); `OK` "Completed" ends it well. A `FAIL` without an open run or ending in "– job skipped" (a load error) is not a run. A run without an end (the digest itself, or one cut off by a restart) is not counted. Dry runs never reach the log file. A run belongs to the week by its start.
3. **Jobs:** names not in kronos.yml are left out and logged (`Left out, no longer in kronos.yml: …`). No finished run of any present job in the week → error, never "no failures".
4. **Message:** one notice, no phone card. Still failing (the latest run of the week failed) first, then the latest failure. Error line: `natlas.Redact`, then cut at 120 characters, in that order, so no part of a secret is left.

Monitors and `kshan_weather` return an error once per outage (`fail_after`, `fail_hours`); their later failed checks are `WARN` + "Completed", so the digest shows `ok since` for them.

## 7. Configuration rules

- `kronos.yml` (gitignored) = `kronos.yml.example` + your options. Container paths only; relative paths are under `paths.vault`; host folders come from `.env` mounts.
- **`${KRONOS_NAME}` / `${KRONOS_NAME:-default}`** in any value (not keys) is replaced at load with that container environment variable (compose.yml passes it from .env under `environment:`). Only `KRONOS_*` names; other `$` text stays. A plain scalar is re-typed after expansion (number, bool, or null when empty → the job's default); a quoted one stays a string. Use block style for such options — `{`/`}` are not allowed unquoted in a flow map.
- Per job: `schedule`, `title`, `group`, `description`, `natlas` (run | dry | off), `enabled`, `timeout`, `catch_up`, `skip_if_busy`, `run_at_start`, `watch` (relative = in the vault; files or folders), `command`, `options`.
- `settings`: `tick_seconds` (10), `timeout_seconds` (900), `catch_up_hours` (48), `alerts` (true).
- `natlas`: `enabled` (false when the block is missing), `default` (run), `hold` ('02:00-04:05', may cross midnight), `expire_minutes` (15), `max_queued` (5), `keep_runs` (50), `poll_seconds` (5), `plugin` (true: write `<paths.natlas>/plugin.yml`).
- `vault_check.location_file` is the path of `data/location.md`; no `paths:` key names that file.
- Every job in a module must have an entry in `kronos.yml.example`; `registry_test.go` fails otherwise.

---

## 8. Outbox, and no locks

**Outbox** — producer side of Omnimo's contract: `<dir>/<unix-ns>-<kind>.json`, written as `.json.tmp` then renamed. JSON v1: `{version: 1, kind: notice|alert|briefing, source: "kronos", title?, text (trimmed, non-empty), created: RFC3339}`. Omnimo sends `text` (a notice's title is not shown, so monitors put it in the text). Dir must be writable by `PUID`.

**No file locks.** Any app may edit the data files at any time (Obsidian, Natlas, Omnimo, Kronos). Kronos reads, changes and atomically replaces a file within milliseconds; an edit saved in that same instant could be lost — accepted trade-off.

---

## 9. Adding things

- **A vault job:** `internal/jobs/<name>.go` with `func init() { job.Register("<name>", fn) }` + `<name>_test.go` + a `kronos.yml.example` entry with `title`, `group`, `description` and `natlas` (dry if it deletes or moves data); rebuild. Template: `archive_rollover.go`. Use `c.Path`, `c.Int/String/Bool/Strings`, the dry-run aware `c.WriteFile/AppendFile/Move/Remove/MkdirAll`, `c.Notify`, `store.*` (and `store.Text` for strings other apps read), `dates.*`, and `c` as the context for network calls. Return an error to FAIL + alert; `c.Log.Skip` + nil for "nothing to do" (Natlas shows it as skip).
- **A monitor:** copy `internal/watch/gold.go` (+ test): `Fetch`, `Show`, `Diff`; register; add `watch_<name>` to the example.
- **A module:** new package under `internal/` with a `doc.go`, jobs registered in `init()`, import it in `main.go` and `registry_test.go`, jobs in the example, a section here.
- **A script job:** file in `./scripts` + `command:` entry + restart (no rebuild).
- **A new path:** `config.defaultPaths` (relative to the vault) + the example's `paths:` (+ a mount and `.env` variable if it is outside the vault).
- **A personal value:** a `KRONOS_*` line in `.env.example` and under `environment:` in compose.yml, `${KRONOS_…}` in kronos.yml.example.

Remove a job: delete its files and its example/kronos.yml entries; a job-only path can go from `defaultPaths`.

---

## 10. Tests

`go test ./...` (also in `docker build` and CI; `go test -race ./...` passes):

- **core:** dates, store (error messages, round-trip order, PyStr/PyFloat/escape, UniquePath, PyYAML-safe Text/Lines), outbox, config (defaults, unknown keys, `${KRONOS_*}`, relative paths, natlas block, job modes), scheduler (outcomes, command env/exit/stderr/timeout, bad jobs alerted, catch-up order, Prev, watch debounce and put-off, own writes, one job at a time, skip_if_busy, run_at_start, Submit + hooks + dry-run rules, Tail), CLI test flags.
- **jobs:** anchor drift, legacy normalisation, broken file never overwritten, dry run writes nothing, subscription event idempotency, calendar sync (fake Google), agenda from calendar.md and calendar-local.md, partial agenda, arthik drafts, briefing, restarted (reboot or not), vault_check (every problem kind, exclude, notify, dry run, names only, no vault file changes), weekly_digest (both messages, month end, one count per run, old and removed jobs, cut and redaction, missing data, dry run, logs written by the real scheduler), registry = kronos.yml.example, the 19-job schedule.
- **backup:** real archive, retention, dry run, folders, unreadable file fails (needs a non-root user), helpers; server_backup: opened with the right and the wrong password, README, gaps told once, links, limits, retention, dry run, password rules.
- **natlas:** contract round trip (Kronos fields filled, unknown keys/records/comments kept, log redacted), every refusal and expiry, busy and queue limits, nightly hold, parse failure never wipes (one alert), result re-applied after a stale overwrite (no second run), trimming to the monthly log, Syncthing conflict merge, restart recovery, jobs.md written only on change, Human, Redact, shipped plugin.yml = contract.
- **kshan, watch:** as before (§6.9–6.10); weather without any location skips; gold needs a city.

---

## 11. Differences from Taskmaster (intended)

| Area | Taskmaster | Kronos |
|---|---|---|
| Telegram | own bot token | outbox → Omnimo (no token in Kronos) |
| Briefing AI | called old nimo:1418 | Omnimo writes the commentary |
| Month-end dates | drift (31 Jan → 28 Feb → 28 Mar) | `anchor_day` keeps 31 Mar |
| `once` / `normal` | `once` never became pending | read as `none` / `medium`, normalised |
| Missed runs | skipped | caught up once on start (48 h) |
| Health site | nightly only, 6-theme PWA | retired in 1.2.5 (HealthWealth) |
| Alerts | "Exited with code 1" | the real error message |
| Schedule | 01:10–03:10 | 02:15–03:58 + 05:40 briefing (§6.1) |
| YAML | PyYAML re-quoted, dropped comments | quoting/comments kept; content identical |
| New | — | `@manual`, `watch:`, `command:`, `options:`, `skip_if_busy`, `run_at_start`, `--dry-run`, `list/next/health/notify`, monitors, vault_check, weekly_digest |

Parity check (2026-10-05): an edge-case fixture set run through every Python task and Go job — all 16 outputs matched (YAML content and order, `daily.md`, `note.md`, health-site files byte for byte, inbox/archive layout, outbox messages).

---

## 12. Known limits

- Jobs are sequential; a slow job delays the next (all jobs < 1 s except network ones, bounded by their timeouts).
- An abandoned (timed-out) Go job keeps running in the background until it returns.
- `event_archive` ages events by `date`, not close date.
- Daemon crash count never resets.
- Catch-up only for jobs that ran at least once under Kronos.
- File watch is polling, not inotify (a folder's mtime changes when a file is added, so `watch:` works on folders too).
- `kronos run` from a shell does not update jobs.md (only the scheduler's runs do).
- Monitors scrape public pages: a site redesign shows up as a failed check (alert after `fail_after`); fix the pattern/parser.

---

## 13. Versions

Every version is in CHANGELOG.md.

Ask for changes by sharing this file plus only the file(s) being changed.

---

## 14. Function index

Every function and method, by file (non-test), with its one-line comment. Generated from the source; functions from before 1.2.5 without a comment are listed by name.

#### `cmd/kronos/check.go`

- `check` — validates kronos.yml, its folders and the Natlas integration; exit 1 on any FAIL.

#### `cmd/kronos/main.go`

- `main`
- `fatal`
- `serve`
- `runJob` — runs one job now, logs like a scheduled run, and records its state.
- `testOptions` — turns the test flags into run options; --now is only allowed in a dry run.
- `list` — prints one line per job, the schedule in the same words as Natlas; verbose adds the cron and the description.
- `next`
- `health` — reports each scheduled job: FAIL if its last run failed or a
- `firstLine`
- `notify`

#### `internal/backup/server.go`, `server_docs.go`

- `CheckPassword` — says what is wrong with the archive password, never the password itself.
- `serverBackup` — the job; `serverPlan.walk` / `write` collect and lock; `verifyLocked` opens and reads all of it.
- `reportMissing` — logs the gaps every night, sends them only when the list changed.
- `serverReadme`, `howToOpen` — README.md in the archive, HOW-TO-OPEN.md beside it.

#### `internal/backup/backup.go`

- `init` — registers the job
- `notesBackup`
- `writeArchive` — streams the vault into path (gzip over tar), fsyncs and closes it.
- `walk` — visits the vault in a stable order; with tw nil it only counts (dry run).
- `addHeader`
- `addFile` — writes one regular file. The size is taken from the open file, and exactly that many
- `zeros.Read`
- `verify` — reads the whole archive back: gzip checksum and every tar entry.
- `expired` — lists this prefix's archives older than keepDays (by mtime), oldest first, never keep.
- `removeStaleTmp` — deletes half-written archives left by a crash or a killed container.
- `syncthingTemp`
- `insideDir` — returns dir when it is src or below it ("" otherwise).
- `mustAbs`
- `size`

#### `internal/config/config.go`

- `Job.IsEnabled` — reports whether the job should be scheduled at all.
- `Job.CatchesUp` — reports whether a missed cron run is caught up on boot.
- `Job.DisplayTitle` — is title:, or the job name with spaces ("notes_backup" → "Notes backup").
- `Config.NatlasMode` — is the job's natlas: mode, or the default from the natlas: block.
- `Load` — reads and validates a kronos.yml.
- `Path` — returns the config file to use: $KRONOS_CONFIG or the default.
- `Parse` — parses kronos.yml contents (file is used in error messages).
- `resolvePaths` — makes every relative path absolute under vault (which must be absolute).
- `Natlas.check` — validates the natlas: block.
- `ParseHold` — parses "HH:MM-HH:MM" into minutes after midnight (the end may be past midnight).
- `clock` — parses "HH:MM" into minutes after midnight.
- `expandEnv` — replaces ${KRONOS_…} in every scalar value below n (mapping keys are left alone).
- `keySet` — builds a lookup set of allowed keys.
- `checkKeys` — rejects unknown keys at the top level, under settings: and in
- `unknownKey` — reports the first key of m that is not allowed.
- `Config.Job` — returns the named job's config.
- `Job.Int` — returns options[key] as an int, or def.
- `Job.String` — returns options[key] as a string, or def.
- `Job.Bool` — returns options[key] as a bool, or def.
- `Job.Strings` — returns options[key] as a list of strings, or def.

#### `internal/dates/dates.go`

- `New` — returns the civil date y-m-d.
- `Today` — returns today's civil date in the local time zone.
- `Format` — renders a civil date as YYYY-MM-DD.
- `ParseISO` — parses what Python's date.fromisoformat accepts for our data:
- `ParseTimestamp` — parses an unquoted YAML timestamp such as 2026-1-5 or
- `build`
- `DaysIn` — returns the number of days in month m of year y.
- `AddMonths` — adds n months, clamping to the target month's last day.
- `AddYears` — adds n years; 29 Feb becomes 28 Feb in non-leap years (and
- `floorDiv`
- `floorMod`
- `ParseRule` — parses daily | weekly | monthly | quarterly | yearly or
- `allDigits`
- `Rule.MonthBased` — reports whether the rule steps by months or years, the only
- `Rule.Step` — returns d advanced by one occurrence of the rule.
- `Advance` — returns the next date for a rule string; false if the rule is
- `RollForward` — advances d by rule until it is on or after until. A date
- `AnchorDay` — returns the day of month month/year rules should aim for.

#### `internal/job/diff.go`

- `Diff` — renders a compact line diff between a file's current and new
- `splitLines`

#### `internal/job/job.go`

- `Register` — makes a job available under name. Call it from an init() in
- `Lookup` — returns the job registered under name.
- `Names` — lists all registered jobs, sorted.
- `NewCtx` — builds the context for one run.
- `Ctx.Path` — returns a configured path (paths: in kronos.yml). An unknown key is a
- `Ctx.OptionalPath` — is a configured path, or "" when unset or set to "" (read-only fallbacks).
- `Ctx.VaultFile` — resolves a job option holding a file path: relative → under paths.vault.
- `Ctx.Int` — Int, String, Bool and Strings read this job's options: block.
- `Ctx.String`
- `Ctx.Bool`
- `Ctx.Strings`
- `Ctx.Notify` — queues a Telegram message via Omnimo's outbox. kind is
- `Ctx.PhoneInbox` — drops one message into the phone's inbox (frontmatter title/from/date), for Kshan's Inbox widget.
- `titleSuffix`
- `Ctx.WriteFile` — atomically replaces path. In a dry run it prints a diff instead.
- `Ctx.AppendFile` — appends text to path (created if missing).
- `Ctx.Move` — renames src to dst, falling back to copy+delete across filesystems.
- `Ctx.Remove` — deletes a file.
- `Ctx.MkdirAll` — creates a folder and its parents.
- `indent`

#### `internal/job/log.go`

- `NewLogger` — returns a logger for one job (or "kronos" for the scheduler).
- `Logger.Start` — Levels, same names as Taskmaster.
- `Logger.Info`
- `Logger.OK`
- `Logger.Skip`
- `Logger.Warn`
- `Logger.Fail`
- `Logger.Daemon`
- `Logger.Write` — logs one line at the given level.
- `center` — pads like Python's f"{s:^5}" (extra space goes to the right).

#### `internal/jobs/archive_rollover.go`

- `init` — registers the job
- `archiveRollover`

#### `internal/jobs/arthik_subscriptions.go`

- `init` — registers the job
- `arthikSubscriptions`
- `subEventID` — is the id subscription_update gives a subscription's due event.
- `subDraft` — is one kronos.md entry, in the layout Arthik reads.

#### `internal/jobs/calendar_sync.go`

- `init` — registers the job
- `calendarSync`
- `calendarDoc` — builds calendar.md: entries sorted by date, then time (all-day first), then title.
- `categoryOverrides` — reads options.categories: calendar name or id → your category (lower-cased).
- `lowerSet`
- `firstNonEmpty`
- `accessToken` — returns a valid access token from token.json, refreshing it
- `parseExpiry`
- `googleGet` — GETs one Calendar API page into out.
- `fetchCalendars` — lists every calendar shown in Google Calendar (hidden ones are skipped).
- `fetchEvents` — returns one calendar's events in [from, to), repeats expanded.
- `gTime.local` — returns the moment in the container's time zone and whether it has a time of day.
- `calCategory` — sorts an entry by what Google says it is.
- `snippet`

#### `internal/jobs/daily_update.go`

- `init` — registers the job
- `dailyUpdate`
- `readList` — returns the mappings under key; a broken file is recorded in
- `buildAgenda`
- `calendarPrefix` — is the category in capitals ("BIRTHDAY- ", "FESTIVAL- " …); plain events are "CALENDAR- ".
- `calendarTitle` — drops Google's "'s birthday" suffix, so birthdays read "BIRTHDAY- Asha".

#### `internal/jobs/event_archive.go`

- `init` — registers the job
- `eventArchive`
- `idKey` — compares ids by type and value, like Python's == (1 != "1").

#### `internal/jobs/event_update.go`

- `init` — registers the job
- `eventUpdate`
- `normalizeLegacy` — rewrites the old values Omnimo's shared schema replaced:
- `validateEvents` — warns about missing or invalid fields; it never changes data.
- `moveOverdueOneTime` — open/pending one-time events in the past → today, pending.
- `advanceOverdueRecurring` — open/pending recurring events in the past → next
- `reopenClosedRecurring` — closed recurring events → next occurrence (always
- `purgeOldClosed` — drops closed one-time events older than purge_after_days
- `sortEvents` — active first, then by date, then by priority (stable).

#### `internal/jobs/helpers.go`

- `pyGet` — is Python's str(d.get(key, def)): def when the key is missing,
- `firstTruthy` — is Python's `a or b or default` over several fields.
- `isOneTime` — frequency missing, null, "" or "none" (legacy "once" too —
- `isActive` — status is "open" or "pending".
- `label` — is how an event is named in log lines: id, else title, else "?".
- `ruleAnchor` — returns the anchor day to use when stepping current by rule
- `rememberAnchor` — records the anchor after a date was moved by a month/year
- `slugify` — is Python's "".join(c if c.isalnum() else "-" for c in s.lower()).strip("-").
- `readText` — reads a file like Python's read_text(errors="replace"):
- `isDir` — reports whether path is an existing directory.
- `isFile` — reports whether path is a regular file (following symlinks), like
- `missingDir` — is the error for a required folder that doesn't exist.

#### `internal/jobs/inbox_archive.go`

- `init` — registers the job
- `inboxArchive`

#### `internal/jobs/nimo_briefing.go`

- `init` — registers the job
- `nimoBriefing`

#### `internal/jobs/restarted.go`

- `init` — registers the job
- `restarted`
- `ramUsage` — reads /proc/meminfo: used and total GB and percent used.
- `hostUptime` — reads /proc/uptime (not namespaced: the host's uptime).

#### `internal/jobs/subscription_update.go`

- `init` — registers the job
- `subscriptionUpdate`
- `loadSubscriptions` — returns the list, also accepting the legacy
- `updateSubscriptions`
- `createDueEvent` — appends a pending one-time event for a subscription due
- `sortSubscriptions` — active first, then by next due date (stable).

#### `internal/jobs/vault_check.go`

- `init` — registers the job
- `vaultCheck`
- `scanVault` — lists conflict copies and folders that cannot be opened, as vault paths.
- `vaultFiles` — are the data files to check, each with the parser its job uses.
- `listFile` — checks a mapping whose key, if set, is a list of mappings (daily_update, the Natlas bridge).
- `validYAML` — checks a file Kronos has no parser for: readable, and YAML (or a --- frontmatter block).
- `vaultName` — is p relative to the vault, with slashes (its base name when it lies outside).
- `inExcluded` — reports whether a file lies in an excluded folder.
- `anyEnabled` — reports whether one of these jobs is in kronos.yml and switched on.
- `problemText` — lists the file names by heading; names beyond maxNames are only counted.
- `reportProblems` — sends one message per channel; one failing channel does not stop the other.

#### `internal/jobs/weekly_digest.go`

- `init` — registers the job
- `weeklyDigest`
- `readLogs` — joins the monthly logs from one time to another; every one of them must be readable.
- `parseRuns` — finds every run in the log text, by job name, oldest first.
- `finishedBetween` — keeps the finished runs that started between two times.
- `failuresOf` — sums up one job's runs (oldest first, at least one).
- `digestText` — is the one-line summary and the message below its heading.
- `shortError` — hides secrets like the Natlas log does, then cuts (a cut secret would not be recognised).
- `plural` — is "1 job", "2 jobs".

#### `internal/kshan/events.go`

- `init` — registers the job
- `kshanEvents`
- `eventFor` — is the event.md record for a draft.
- `loadDrafts` — reads a drafts file; missing = none. Kshan items are text (+ created), RahiOS items
- `CheckDrafts` — reads a drafts file like kshan_events does and reports why it can't be used.
- `kshanDraft`
- `parseStamp` — reads "2026-11-12 19:30:00" (or with T, or without seconds) in local time.

#### `internal/kshan/weather.go`

- `init` — registers the job
- `kshanWeather`
- `runReason` — says why this run happened, for the log line.
- `fallbackLocation` — is options lat/lon/place (from .env via ${KRONOS_LAT} etc.); ok = a valid lat/lon is set.
- `readLocation` — reads Kshan's location.md; missing or unusable → the fallback and a reason why.
- `CheckLocation` — reads location.md like kshan_weather does and reports why it can't be used.
- `stripFrontmatter` — accepts both plain YAML and a markdown file with a --- frontmatter block.
- `isFresh` — no fetch needed — weather.md is younger than every−10 min, location.md is not newer
- `current.text`
- `fetchForecast`
- `weatherYAML` — renders the file: dates/times single-quoted, numbers to 1 decimal, null when missing.
- `wmoText` — is the word for a WMO weather code.
- `flowMap`
- `keyNode`
- `numNode` — one decimal place (24 → 24.0, 23.46 → 23.5).
- `intNode`
- `boolNode`
- `coord` — writes a latitude/longitude as given (up to 6 decimals, no trailing zeros).
- `round1`
- `at`
- `failFile` — lives next to Kronos's state.json (not in the phone's folder).
- `weatherFailed`
- `weatherRecovered`

#### `internal/kshan/when.go`

- `ParseWhen` — reads "dentist fri 5pm", "call mom tomorrow", "rent 1 dec", "flight 2026-12-20 06:30".
- `markUsed` — marks n words from i, and a linking word right before them ("on fri", "at 5pm").
- `init` — registers the job
- `dateAt` — reads a date starting at words[i]; n = words it used.
- `timeAt` — reads "5pm", "5 pm", "5:30pm", "17:00", "noon".
- `dayMonth` — builds a date; without a year it is the next such day on or after base.
- `mkDate`
- `nextWeekday` — is the first wd on or after from.
- `atoi`
- `capitalise`

#### `internal/natlas/bridge.go`

- `New` — prepares the bridge from config, state.json and the previous jobs.md (for log tails).
- `Bridge.seed` — loads the last results (state.json + log tails of the old jobs.md) and the tracked requests.
- `Bridge.Ready` — is called once the schedule is known: fix requests cut off by a restart, write both files.
- `Bridge.writePlugin` — keeps <paths.natlas>/plugin.yml equal to the shipped one (Natlas loads the tab from there).
- `Bridge.JobStarted` — marks the job running in jobs.md (and its request in runs.md).
- `Bridge.JobFinished` — records the result: jobs.md for real runs, runs.md for Natlas requests.
- `Bridge.Loop` — checks runs.md every poll_seconds until ctx ends.
- `Bridge.saveOwn` — writes the tracked requests to natlas_runs.json.
- `Bridge.alert` — sends a Telegram alert (failures Natlas cannot show).

#### `internal/natlas/contract.go`

- `finished` — reports a final runs.md status.
- `has` — reports whether list contains s.
- `ValidatePlugin` — checks a Natlas plugin.yml against this contract (Natlas 1.0.4 `view: jobs`) and returns the problems.

#### `internal/natlas/jobs.go`

- `Bridge.writeJobs` — rewrites jobs.md when anything but the time changed (force: always, at start).
- `Bridge.jobRecord` — is one job's entry (JobFields order).
- `timeNode` — is a quoted local timestamp, or ” for none.
- `orDefault` — is s, or def when s is empty.
- `previousJobs` — reads the old jobs.md (if any) for log tails across restarts.
- `removeConflicts` — deletes Syncthing conflict copies of a file Kronos alone owns.

#### `internal/natlas/redact.go`

- `Redact` — hides tokens, passwords and key-like strings in one line.
- `RedactAll` — redacts every line.

#### `internal/natlas/runs.go`

- `Bridge.process` — reads runs.md, takes up new requests, re-applies known results and writes it back
- `Bridge.decide` — checks a new request (CONTRACT.md "Refusals") and returns it queued, refused or expired.
- `Bridge.submit` — hands an accepted request to the scheduler, unless the nightly hold is on or the job is busy.
- `Bridge.held` — reports whether now is inside natlas.hold, and when the hold ends.
- `applyResult` — writes Kronos's view of a request into its record; true if a value changed.
- `Bridge.trim` — keeps natlas.keep_runs records: the oldest finished ones move to logs/kronos/runs_YYYYMM.md.
- `Bridge.appendHistory` — adds finished runs to logs/kronos/runs_YYYYMM.md (one YAML list per month).
- `Bridge.mergeConflicts` — appends records that only a Syncthing conflict copy of runs.md has
- `moveFirst` — puts key first in a mapping (the updated line on top).
- `reqKey` — identifies a request: Natlas reuses ids (calendar-sync, calendar-sync-2 …) once old runs are gone.
- `parseStamp` — reads 'YYYY-MM-DD HH:MM:SS' (or with T, or without seconds) as local time, or ISO 8601 with an offset (Natlas).
- `readFile` — returns a file's bytes and a size/mtime signature.
- `dryWord` — is ", dry run" for log lines about dry runs.
- `sortRequests` — orders requests by when Kronos first saw them.

#### `internal/natlas/schedule.go`

- `Human` — describes a job's schedule in words, for Natlas and `kronos list`: "daily 03:55", "Mon 11:35", "at start".
- `humanSchedule` — handles the shapes kronos.yml uses; anything else stays as written.
- `weekdays` — words a day-of-week field: "1" → Mon, "1,4" → Mon, Thu, "1-5" → Mon–Fri; 0 and 7 are Sun.
- `nums` — parses "5" or "17,47" into numbers.
- `isNum` — reports whether s is a whole number.

#### `internal/outbox/outbox.go`

- `Write` — queues one message: <dir>/<unix-ns>-<kind>.json, written as .tmp

#### `internal/scheduler/run.go`

- `Execute` — runs one job to completion and returns its error. It is used by
- `ExecuteWith` — is Execute with manual-run overrides.
- `runCommand` — runs a command job. The child gets the container's
- `lockedWriter.Write`
- `commandEnv`
- `lastLines`
- `Alert` — sends a failure to Telegram via Omnimo (best effort).

#### `internal/scheduler/scheduler.go`

- `ParseSchedule` — classifies a schedule string; cron strings are parsed.
- `Prev` — returns the latest scheduled time in (now-window, now], or zero.
- `Scheduler.SetHooks` — registers the run observer (call before Run).
- `Scheduler.Submit` — queues one run of a scheduled job now (Natlas). It never runs two copies of a job.
- `Scheduler.Busy` — reports whether the named job is running or waiting in the queue.
- `Scheduler.NextRun` — is the job's next scheduled slot (zero when none or while it is queued).
- `Scheduler.Scheduled` — reports whether the job is loaded (enabled, valid, implemented).
- `Scheduler.task`
- `New` — validates every job. A job with a bad schedule or no implementation
- `Scheduler.Run` — schedules jobs until ctx is cancelled, then lets the running job
- `Scheduler.catchUp` — queues cron jobs whose last slot was missed while Kronos was down.
- `Scheduler.enqueueDue`
- `Scheduler.busy` — reports whether a job is running or waiting in the queue.
- `Scheduler.enqueue`
- `Scheduler.worker` — runs queued jobs one at a time.
- `Scheduler.execute` — runs one queued request and reports how it went. Dry runs write no log file,
- `Scheduler.fail`
- `Scheduler.checkWatches`
- `Scheduler.quiet` — is how long a watched file must stay unchanged before its job runs.
- `Scheduler.putOff` — drops a queued run whose watched file has just changed; checkWatches queues it
- `signature` — identifies a file version by size and modification time.
- `Scheduler.superviseDaemons`
- `Scheduler.startDaemon`
- `runDaemon` — runs a daemon until it exits or ctx is cancelled.
- `Scheduler.stopDaemons`

#### `internal/scheduler/tail.go`

- `NewTail` — returns a Tail that keeps max lines.
- `Tail.Write` — splits p into lines and keeps the newest ones.
- `Tail.add` — stores one line and notes its log level.
- `Tail.Lines` — returns the kept lines (a trailing partial line included).
- `Tail.Outcome` — is the run's status (ok | skip | fail) and a one-line summary.
- `parseLogLine` — splits "[ts] [LEVEL] [job] message" into level and message.

#### `internal/state/state.go`

- `Load` — reads the state file; a missing file is an empty state.
- `Record` — stores one run's outcome (atomic write).

#### `internal/store/files.go`

- `AtomicWrite` — writes data via a hidden temp file in the same folder, fsyncs
- `AtomicWritePerm` — is AtomicWrite with explicit permissions (0o600 for secrets).
- `UniquePath` — returns dir/name, or dir/stem_1.ext, dir/stem_2.ext … if taken,
- `splitExt` — mirrors pathlib's stem/suffix: ".bashrc" has no suffix,
- `exists`
- `Excluded` — rel (slash-separated) or its base name matches one of the patterns.

#### `internal/store/pystr.go`

- `PyStr` — renders a YAML value the way Python's str() renders what PyYAML
- `PyRepr` — is Python's repr() for values nested inside lists/dicts.
- `pyQuote`
- `parseYAMLFloat`
- `PyFloat` — formats a float like Python's repr(): shortest round-trip digits,
- `PyHTMLEscape` — is Python's html.escape(s, quote=True).

#### `internal/store/pyyaml.go`

- `Text` — returns a string node that PyYAML (YAML 1.1) reads back as the same string:
- `Number` — returns a plain float/int node as written (e.g. "12.5").
- `Bool` — returns a true/false node.
- `PyImplicit` — reports whether PyYAML's resolvers would turn the plain scalar s into something
- `Lines` — returns a literal block node (|) for multi-line text such as a log tail.

#### `internal/store/yaml.go`

- `LoadMapping` — parses a YAML file whose root must be a mapping.
- `ParseMapping` — parses raw YAML whose root must be a mapping. name is used
- `LoadRecords` — returns the list of mappings under key. Python:
- `RecordList` — validates a node as a list of mappings (Python: `data[key] or []`
- `RecordsYAML` — renders "updated: <stamp>\n\n" + {key: records}. It refuses an
- `Encode` — renders a node as block-style YAML with 2-space indents. Mappings
- `blockStyle`
- `NewMapping` — returns an empty mapping node.
- `Resolve` — follows a YAML alias (*anchor) to its target.
- `Has` — reports whether mapping m has key.
- `Get` — returns the value for key in mapping m, or nil. With duplicate keys
- `index`
- `Set` — replaces the value for key, or appends key at the end of the mapping.
- `Delete` — removes every occurrence of key from mapping m.
- `Str` — returns a plain string node.
- `Date` — returns a single-quoted date string node ('2026-10-06'), the same
- `Quoted` — returns a single-quoted string node.
- `Seq` — returns a list node.
- `Int` — returns an integer node.
- `IsNull` — reports a missing value or YAML null (~, null, empty).
- `Scalar` — returns the raw text of a non-null scalar.
- `Field` — returns the raw scalar text of m[key] ("" when missing, null or
- `Equals` — reports whether m[key] is the string want (Python: d.get(k) == "want").
- `Truthy` — is Python truthiness for a YAML value.
- `ParseInt` — parses a YAML integer (decimal, 0x, 0o, 0b, underscores).
- `DateOf` — parses m[key] the way Python's parse_date() does: an unquoted YAML
- `IntOf` — returns m[key] as an int when it is an integer scalar.
- `Copy` — returns a deep copy of a node.

#### `internal/watch/client.go`

- `NewClient` — uses options.timeout_s (default 30) per request.
- `Client.Get` — returns a page's body; a network error or 5xx is retried once after 5 s.
- `Client.get`
- `Text` — is the visible text of an HTML fragment: tags dropped, entities decoded, spaces collapsed.
- `Attr` — is an attribute's value inside one tag's attribute text ("" when absent).
- `Number` — parses "1,47,153.50" (Indian or Western grouping) → 147153.5.
- `Commas` — formats 13479 → "13,479" and 13479.5 → "13,479.50".

#### `internal/watch/domains.go`

- `init` — registers the job
- `fetchDomains`
- `scrapeSource`
- `cells`
- `parseDomainOffer` — reads the #domain-list table (name, new, [icann fee], renew, transfer)
- `parseTLDList` — reads the first table whose header has Registration, Renewal and Transfer.
- `dollars` — is the last $ amount in a cell ("€ →$72.52" → 72.52); nil if none.
- `registrarKey`
- `score` — is the value ranked on; false when a needed price is missing.
- `rankOffers` — keeps each registrar's best quote and returns the cheapest `top`.
- `showDomains`
- `Offer.prices`
- `diffDomains` — reports TLDs whose ranking changed (registrar or prices).
- `usd`
- `round2`
- `sortedKeys`

#### `internal/watch/gold.go`

- `init` — registers the job
- `fetchGold`
- `goldFrom` — reads one page.
- `parseGold` — finds the rate in the page's visible text.
- `Gold.line`
- `sourceNote`
- `diffGold`
- `orUnknown`
- `host` — is "angelone.in" for "https://www.angelone.in/…".
- `title` — capitalises a city name: "new delhi" → "New Delhi".

#### `internal/watch/rewards.go`

- `init` — registers the job
- `Item.url`
- `fetchRewards`
- `parseRewards` — reads every /redeem/sku/<id> card on one page.
- `sortedCatalog`
- `keepRewards` — after a partial fetch, items from the pages that failed stay.
- `showRewards`
- `Item.line`
- `diffRewards` — new items always; points changes and removals per options.
- `firstN`

#### `internal/watch/watch.go`

- `Register` — adds the monitor as job watch_<Name>.
- `Run` — fetches, compares with the stored values, stores and notifies on change.
- `channels` — is options.notify, else the monitor's default.
- `send` — delivers a message on every configured channel.
- `load`
- `save`
- `same` — compares two values by their YAML form (what is stored).
- `failuresFile`
- `failed`
- `recovered`
- `loadCounts`
- `saveCounts`
- `clip` — shortens text to n bytes on a line break (Telegram's limit is 4096).
