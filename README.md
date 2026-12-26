# Kronos

A small, modular **job scheduler** for a self-hosted homelab — one static Go binary in one container.

- **One file per job.** A job is a Go function that registers itself; switch it on with one entry in `kronos.yml`.
- **Or just a script.** Any job can run a command instead; drop a script into `scripts/` and restart — no rebuild.
- **Plain-file data.** Jobs work on YAML-in-`.md` files, so the data stays human-editable (Obsidian-friendly).
- **Telegram without a token.** Messages are handed to a chat bot through a shared *outbox* folder ([Omnimo](https://gitlab.com/niharokz/omnimo) delivers them).
- **Safe by default.** Atomic writes, refusing to save empty lists, catch-up after downtime, timeouts, failure alerts, and `--dry-run` for every job.
- **A tab in Natlas.** Every job, its last result and log, and Run / Dry run buttons — through two shared files, no API and no port (see [Natlas](#natlas--the-kronos-tab)).

---

## Contents

- [How it works](#how-it-works)
- [Included jobs](#included-jobs)
- [Data files](#data-files)
- [Vault check](#vault-check)
- [Weekly digest](#weekly-digest)
- [Kshan — the phone's widgets](#kshan--the-phones-widgets)
- [Natlas — the Kronos tab](#natlas--the-kronos-tab)
- [Monitors — watch_*](#monitors--watch_)
- [Setup](#setup)
- [Configuration](#configuration)
- [Adding a job](#adding-a-job)
- [Command line](#command-line)
- [Logging and alerts](#logging-and-alerts)
- [Design conventions](#design-conventions)
- [Project layout](#project-layout)

---

## How it works

`kronos serve` reads `kronos.yml` and runs each job on its schedule:

| `schedule:` | Runs |
|---|---|
| `"30 2 * * *"` | Standard 5-field cron, in the container's time zone (`TZ`). |
| `@startup` | Once, each time Kronos starts. |
| `@daemon` | Kept running; restarted 30 s after it exits; gives up after 5 crashes. |
| `@manual` | Only via `kronos run <job>` (or a watch, below). |

Any job can also have `watch: [files]`: it then runs again ~10–20 s after one of those files changes (debounced, so a burst of saves triggers one run). If the file changes again while the run waits in the queue, the run waits until the file is quiet.

**Execution model**

- Jobs run **one at a time**, in the order they become due; jobs due in the same minute run in `kronos.yml` order.
- A job's next run is computed from when it **finished**, so a long run skips a slot instead of piling up.
- **Catch-up:** if the host was off when a job was due, Kronos runs the missed slot once when it starts (within `catch_up_hours`, default 48), in slot order. Opt out per job with `catch_up: false`.
- **Skip if busy:** a cron job with `skip_if_busy: true` skips its slot (instead of waiting) when another job is running or queued. Its next run is the next slot.
- **Run at start:** a cron job with `run_at_start: true` also runs once each time Kronos starts (e.g. `kshan_weather`, so the phone has fresh weather after a restart).
- Every run has a **timeout** (default 15 min). Go jobs are abandoned, command jobs are killed.
- A failing run (error, panic, timeout, non-zero exit) is logged as `FAIL` and sent as a Telegram **alert**.
- On stop, the running job finishes first (compose gives it `stop_grace_period`), then daemons are stopped.

---

## Included jobs

Listed in the order they run. "Natlas" is what the Natlas tab may start: **run** (Run and Dry run), **dry** (Dry run only — the job deletes or moves data) or **off**.

| Job | Default schedule | What it does | Natlas |
|---|---|---|---|
| `restarted` | at start, after a host reboot | Telegram notice with time, host uptime and RAM, only when the host has been up for less than 10 minutes. A container restart sends nothing. | off |
| `inbox_archive` | daily 02:15 | Moves inbox files not modified for 30 days to the archive, never overwriting (`todo.md` → `todo_1.md`). | dry |
| `event_archive` | daily 02:25 | Moves closed one-time events older than 30 days into a backup file. | dry |
| `subscription_update` | daily 02:35 | Rolls overdue due dates forward by their cycle; a subscription due **today** gets a one-time `pending` event. | run |
| `arthik_subscriptions` | daily 02:45 | Subscriptions that fall due become drafts in Arthik's inbox (`data/finance/inbox/kronos.md`); drafts older than 60 days are dropped. | dry |
| `event_update` | daily 02:55 | Overdue one-time events → today as `pending`; overdue recurring → next date; closed recurring → reopened; purges closed one-time events after a year; sorts. | dry |
| `calendar_sync` | daily 03:15 and 13:15 | Copies every visible Google Calendar (your events, contact birthdays, holidays, shared calendars) into `calendar.md` — read-only API, 7 days back to 365 ahead. | run |
| `daily_update` | daily 03:35 | Writes the agenda: **Overdue**, **Due Today**, **Upcoming (7 days)** — events, subscriptions, `calendar.md` and your own `calendar-local.md` (lines start with the category, e.g. `BIRTHDAY- Asha`, `REMINDER- Renew passport`). | run |
| `archive_rollover` | 1 Jan 03:45 | Moves loose archive files into a folder named after the previous year. | off |
| `notes_backup` | daily 03:55 | The whole vault → one `notes_YYYYMMDD_HHMMSS.tar.gz` in the backups folder (`.env KRONOS_BACKUP`), read back and checked before it is kept; archives older than 30 days are deleted after a good backup. | run |
| `vault_check` | daily 03:58, after the backup | Looks for Syncthing conflict copies and for data files that are broken or missing; tells you their names (see [Vault check](#vault-check)). Only reads the vault. | run |
| `server_backup` | daily 04:01 | `.env` files, passwords, keys and small settings of the server → one file locked with a password, opened once before it is kept; older than 30 days are deleted (see [Server backup](#server-backup)). | run |
| `nimo_briefing` | daily 05:40 | Sends the agenda as a *briefing* — the bot posts it and adds an AI commentary. | run |
| `weekly_digest` | Sunday 09:15 | One Telegram message about the week's failed runs, by job (see [Weekly digest](#weekly-digest)). Only reads the Kronos logs. | run |
| `watch_rewards` | 09:40, 15:40, 21:40 | Monitor: new items and points changes in the public Microsoft Rewards (India) catalog. | run |
| `watch_gold` | daily 11:15 | Monitor: gold rate per gram for your city (`.env KRONOS_CITY`, default 22K). | run |
| `watch_domains` | Monday 11:35 | Monitor: cheapest registrar per TLD (default `.ar`, transfer + 1st renewal). | run |
| `kshan_events` | when the phone's `events.md` changes, and hourly at :17 as a backup | Kshan: event drafts typed on the phone (`e dentist fri 5pm`) become events in `event.md`. | run |
| `kshan_weather` | hourly at :20 from 05:20 to 23:20, at start, and when the phone's location changes | Kshan: weather for the phone's location from open-meteo into `logs/kshan/weather/weather.md` for the Clock widget. | run |

The defaults are spread so that **no two jobs share a minute**: lanes at :17 (`kshan_events`) and :20 (`kshan_weather`), and the nightly jobs 10 minutes apart in dependency order (subscriptions before Arthik drafts and events, everything before the agenda, the backup after the vault jobs, the vault check after the backup, the agenda before the briefing). `kronos.yml.example` lists the jobs in the order they run — start, the day's jobs by time, then the hourly lanes — with each job's `title`, `group`, `description`, Natlas mode and every option default.

`kronos jobs` lists the built-in jobs; options per job are documented at the top of its file (`internal/jobs/`, `internal/backup/`, `internal/kshan/`, `internal/watch/`).

---

## Data files

All are YAML. List files start with an `updated: <timestamp>` line. **Unknown fields are kept** — other tools can add their own.

### `event.md`

```yaml
events:
  - id: renew-passport          # unique; auto-created ones look like sub-<name>-<date>
    title: Renew passport
    date: '2026-10-15'          # YYYY-MM-DD
    status: open                # open | pending | closed
    frequency: none             # none | daily | weekly | monthly | quarterly | yearly | "N days|weeks|months|years"
    priority: high              # high | medium | low
    last_done: '2026-09-15'     # set when a recurring event reopens
    anchor_day: 31              # set automatically for month-end items (see below)
```

- **open** – upcoming · **pending** – due/overdue, needs action · **closed** – done.
- Closing a recurring event — even early — reopens it at its **next** occurrence.
- `anchor_day` keeps a 29th–31st monthly/yearly item on its day: 31 Jan → 28 Feb → **31 Mar**. It is ignored if you move the date by hand.

### `subscription.md`

```yaml
subscriptions:
  - name: Music streaming
    status: active              # active | cancelled
    next_due_date: '2026-10-20'
    cycle: monthly              # same rules as frequency
    cost: 99                    # any extra fields are preserved
```

### `calendar.md` (generated by `calendar_sync`)

```yaml
type: calendar
version: 1
last_sync: '2026-10-17'
events:                         # one entry per day an event repeats, sorted by date, time, title
  - id: 7kq2…_20261020           # Google's event id (stable per repeat)
    title: Jane's birthday
    date: '2026-10-20'
    category: birthday          # one tag per entry — see the list below
    calendar: Personal
  - id: 3fh8…
    title: Dentist
    date: '2026-10-18'
    time: '10:30'               # only for timed events (container time zone)
    category: event
    calendar: Personal
    location: Main Street          # only when set
  - id: 9ab1…
    title: Goa trip
    date: '2026-10-24'
    end: '2026-10-26'           # only for multi-day events (last day, inclusive)
    category: event
    calendar: Personal
```

`category` comes from what Google says the entry is:

| `category` | From |
|---|---|
| `birthday` | contact and your own birthdays |
| `anniversary` | contact anniversaries |
| `holiday` | a holiday calendar's public holidays |
| `festival` | a holiday calendar's observances (festivals, days that aren't public holidays) |
| `reservation` | flights, hotels, tickets Google found in Gmail |
| `out_of_office` · `focus_time` · `working_location` | those Google Calendar entry types |
| `event` | everything else |
| *your own* | `options.categories` maps a calendar to a category, e.g. `{ Family: family, Cricket: sport }` — it wins over the above |

Rewritten on every sync (Google is the source of truth — edit events in Google Calendar). If Google fails or returns nothing, the old file is kept.

### `calendar-local.md` (your own entries, Natlas "My calendar")

```yaml
type: calendar-local
version: 1
events:
  - { id: book-club, title: Book club, date: '2026-10-22', time: '19:30', category: event, location: Library cafe }
  - { id: renew-passport, title: Renew passport, date: '2026-11-03', category: reminder }
```

Read by `daily_update` with the same rules as `calendar.md` (`end` for multi-day entries, `time` shown after the title). A missing file simply adds nothing.

---

## Vault check

`vault_check` runs every night at 03:58, behind `notes_backup` in the queue, and looks for:

- **Syncthing conflict copies** (`*.sync-conflict-*`) anywhere in the vault.
- **Files that cannot be read or parsed:** `event.md`, `subscription.md`, `calendar.md`, `calendar-local.md`, `location.md`, `bookmark.md`, `data/kronos/runs.md`, and Kshan's `events.md` and `weather/location.md`. Each is read by the parser its job uses; `location.md` and `bookmark.md` only need to be valid YAML.
- **Missing files** that a switched-on job needs: `event.md`, `subscription.md`, and `calendar.md` while `calendar_sync` is on.

Problems give one Telegram message and one card in the phone's inbox, with file names only. Nothing found, nothing sent. The job never changes, moves or deletes a vault file.

| Option | Default | |
|---|---|---|
| `exclude` | `[]` | folders to skip whole, by vault path or name, e.g. `[.stversions]` if Syncthing keeps old versions in the vault. `kronos.yml.example` sets `[.trash]`: deleted notes are not checked |
| `notify` | `[telegram, phone]` | where problems go |
| `location_file` | `data/location.md` | the saved-places file (Kshan and Natlas own it) |

Try: `docker exec kronos kronos run vault_check --dry-run`.

---

## Server backup

`server_backup` saves what is in no Git project and no notes folder: `.env` files, passwords, keys and small settings. Every night at 04:01 it writes `server_YYYYMMDD_HHMMSS.tar.gz.age` into the folder `KRONOS_SERVER_BACKUP`: a tar.gz locked with `KRONOS_BACKUP_PASSWORD` in the open format [age](https://age-encryption.org). That folder may be a synced one.

- **Open it:** `age -d server_….tar.gz.age | tar -xz -C <empty folder>`. `HOW-TO-OPEN.md` beside the files says so too, also for Windows.
- **`README.md` inside** lists what is in it, what could not be saved, and how to build a new server from it.
- **Keep the password in another place too.** The `.env` with the password is inside the locked file. A new password locks new files only.
- **Something could not be saved** (no permission, too large, not found), or the file is over 1 MB: one Telegram message when that list changes, a warning in the log every night. An empty or short password fails the job.
- Kronos mounts these folders read-only. Script jobs do not get the password.

| Option | Default | |
|---|---|---|
| `include` | `["*"]` | paths below `paths.server`, `*` within one folder name |
| `exclude` | `[]` | names or paths to leave out |
| `max_file_kb`, `max_kb` | `300`, `1024` | a larger file is left out and reported; a larger archive is kept and reported |
| `prefix`, `keep_days` | `server`, `30` | file name; days kept |

Try: `docker exec kronos kronos run server_backup --dry-run`.

---

## Weekly digest

Every failure sends its own alert. `weekly_digest` adds the overview on Sundays at 09:15: one Telegram message for the 7 days before it runs.

```
Kronos week, 20 Dec to 27 Dec
3 failed runs in 2 jobs

Gold rate: failed 1 time, last Sat 26 Dec 11:15, still failing
  no gold rate found on any source
Google Calendar sync: failed 2 times, last Thu 24 Dec 03:15, ok since
  token refresh failed
```

Without failures the second line is `Jobs: no failures`.

- **`still failing`**: the job's latest run failed. Those jobs come first, then the most recent failure.
- **The error** is the first line of the last one, up to 120 characters, with secrets hidden as in the Natlas log.
- **What counts:** runs marked `FAIL` in the monthly logs, each once: scheduled ones, `kronos run` and real runs from Natlas. Dry runs do not count, nor does a run cut off by a restart. Jobs no longer in `kronos.yml` are left out; the job's own log names them.
- **Checks that only warn are not failed runs.** A monitor fails once, at `fail_after` failed checks in a row, and `kshan_weather` once after `fail_hours`; their later checks only warn until the source works again, so the digest can say `ok since` while the source is still down.
- **Missing data is not good news:** if a log cannot be read, or shows no run in the 7 days, the job fails and alerts.

It changes no data file and has no options. Try: `docker exec kronos kronos run weekly_digest --dry-run`.

---

## Kshan — the phone's widgets

Kshan is the phone's widget app (it replaced the RahiOS launcher). It never goes online itself; Kronos fills its folder (`logs/kshan/`):

| Job | Reads | Writes |
|---|---|---|
| `kshan_weather` | `logs/kshan/weather/location.md` (Kshan's last location), open-meteo (no key) | `logs/kshan/weather/weather.md`: place, lat/lon, now (temp, feels like, words, day/night, humidity), today's min/max/rain chance, the next 6 hours |
| `kshan_events` | `logs/kshan/events.md` — drafts from the `e` command | new events in `data/event.md` |

- **Weather:** reads Kshan's `location.md` (`lat`, `lon`, `place`, `reason`; never written by Kronos) and runs at start, hourly from 05:20 to 23:20 and about 10–20 s after that file changes. No network call while `weather.md` is under 50 minutes old and the location hasn't changed — a location sent with `reason: tap` always fetches. Options: `location_file`, `weather_file` (relative = in the vault), `hours` (6), `every` (60), fallback `lat`/`lon`/`place` for when `location.md` is missing or unreadable (from `.env`: `KRONOS_LAT`, `KRONOS_LON`, `KRONOS_PLACE`; unset → the run is skipped until Kshan writes a location), `timezone` (`auto` = the place's zone), `fail_hours` (6). If open-meteo is down the old file stays; only after 6 hours of failures one alert is sent. Each run logs one line: place, lat/lon, temperature and why it ran (startup / hourly / location changed).
- **Event drafts:** read about 10–20 s after Kshan writes them (once the file has been unchanged for 10 s), and hourly at :17 as a backup. `e dentist fri 5pm` → *Dentist 17:00* on the coming Friday. Understood: `today`, `tomorrow`, weekdays (`fri`, `next fri`), `14 nov`, `nov 14 2027`, `15/12`, `2026-12-20`, `5pm`, `9:30am`, `17:00`, `noon`. No date → the day you typed it. Each draft is imported once (id `kshan-<when it was typed>`); drafts older than `max_age_days` (30) are ignored. Kronos never edits the drafts file.
- **Paths** (all in `kronos.yml`): `phone_inbox`, `kshan_events`. (The old RahiOS fallback `kshan_events_old` is no longer set; it is still read if you add it.)

Try: `docker exec kronos kronos run kshan_weather --dry-run` · `docker exec kronos kronos run kshan_events --dry-run`.

---

## Natlas — the Kronos tab

[Natlas](https://gitlab.com/niharokz/natlas) shows every Kronos job — schedule, next run, last result, the log of the last run — and can start a run or a dry run, on the web and in the phone app. There is no API and no port: Kronos and Natlas share two files in the vault's `data/kronos/` folder.

| File | Written by | Holds |
|---|---|---|
| `jobs.md` | Kronos only | one record per job: title, group, description, schedule in words, next/last run, status, duration, last error, last 40 log lines (secrets redacted), whether Natlas may run it (`natlas_mode`) |
| `plugin.yml` | Kronos | the tab itself, so Natlas needs no install step |
| `runs.md` | Natlas adds a request, Kronos answers | `queued → running → done / failed`, or `refused` / `expired` with the reason |

Kronos checks `runs.md` every 5 seconds. A request is refused when the job is unknown, not allowed (`natlas: off`, or a real run of a `natlas: dry` job), already running or queued, when 5 are already waiting, or if it carries anything but `dry_run`. One made more than 15 minutes before Kronos sees it (phone offline) expires. During the nightly batch (02:00–04:05) a request waits until the batch is done. A failed real run alerts on Telegram like a nightly failure; a dry run changes nothing. Every field and rule: [`integrations/natlas/CONTRACT.md`](integrations/natlas/CONTRACT.md).

**Turn it on** (Natlas 1.0.4 or later, whose `view: jobs` this plugin uses):

1. In `kronos.yml` keep the `natlas:` block with `enabled: true` (the example has it), and give each job a `natlas:` mode (`run`, `dry`, `off`). Restart Kronos; it writes `data/kronos/jobs.md`, `runs.md` and `plugin.yml` (a copy of `integrations/natlas/plugin.yml`).
2. Add `kronos` to `plugins:` in `natlas.yml` and restart Natlas. Natlas loads the plugin from its data folder; nothing is copied into the Natlas repo.
3. Phone app: the plugin arrives with the synced data folder; switch the Kronos list on in the app.

The Natlas data folder must be the vault's `data/` folder (Natlas paths `kronos/…`). A `dry` job's Run now button stays enabled in Natlas 1.0.4 (one switch for both buttons); Kronos refuses the real run with a note. `kronos check` validates the plugin against the contract; `kronos natlas-plugin` prints it. Settings (`kronos.yml`):

```yaml
natlas:
  enabled: true
  default: run          # mode for jobs without natlas:
  hold: '02:00-04:05'   # requests wait while the nightly batch runs
  expire_minutes: 15
  max_queued: 5
  keep_runs: 50         # older finished runs move to logs/kronos/runs_YYYYMM.md
  poll_seconds: 5
  plugin: true          # keep data/kronos/plugin.yml equal to the shipped one
```

---

## Monitors — watch_*

Monitors check something outside the homelab and tell you **only when it changes**. They live apart from the other jobs: code in `internal/watch/` (one file per monitor), state in `paths.watch` (default `/data/notes/logs/watch`), a `watch_<name>` entry in `kronos.yml`. Switch one off with `enabled: false`.

| Monitor | Source | Stored in `<watch>/` | Tells you when |
|---|---|---|---|
| `watch_rewards` | rewards.bing.com/redeem/in (public pages) | `rewards.yml` | a new item appears, or an item's points change (removals optional) |
| `watch_domains` | domainoffer.net, tld-list.com | `domains.yml` | the cheapest registrar or its prices change |
| `watch_gold` | angelone.in, then groww.in, then cleartax.in (first with a rate) | `gold.yml` | the rate per gram differs from the stored one |

**How every monitor behaves**
- **First run** stores the current values as a baseline and sends one "now watching" message.
- **Same values → nothing.** The state file is not rewritten and nothing is sent. A change in details that don't matter (a Rewards item's text) is stored silently.
- **A change** is stored and sent to each channel in `notify:` — `telegram` (via Omnimo) and/or `kshan` (a message in the phone's inbox, `paths.phone_inbox`, id `watch-<name>-YYYYMMDDHHMM`; the old name `rahi` still works).
- **Failures:** a failed check is a warning; `fail_after` failures in a row (default 3) give one FAIL + alert; the next success logs "working again". A Rewards page that fails keeps its old items; an empty or blocked page never replaces good values.
- **Dry run:** `kronos run watch_<name> --dry-run` fetches and prints the current values and what it would send. Nothing is stored or sent, failures aren't counted.

**Options** (under `options:` of the job; all optional)

| Monitor | Option | Default | |
|---|---|---|---|
| all | `notify` | rewards `[telegram]`, others `[telegram, kshan]` | where changes go |
| all | `fail_after` | `3` | failed checks in a row before one alert |
| all | `timeout_s` | `30` | per request (one retry on a network error or 5xx) |
| rewards | `market` | `in` | `/redeem/<market>/…` |
| rewards | `pages` | `[featured, giftcards, donate, sweepstakes]` | catalog tabs to read |
| rewards | `notify_price` / `notify_removed` | `true` / `false` | also tell about points changes / removed items |
| domains | `tlds` | `[ar]` | TLDs, without the dot |
| domains | `rank_by` | `total` | `total` (transfer + 1st renewal), `transfer`, `renew`, `register` |
| domains | `top` | `1` | registrars kept per TLD |
| domains | `sources` / `max_pages` | `[domainoffer, tld-list]` / `5` | drop `tld-list` if it keeps returning 403 |
| gold | `city` / `karat` | `${KRONOS_CITY}` (required) / `22` | `{city}` in `url`, `{karat}` in `pattern` |
| gold | `urls` | Angel One, Groww, cleartax `…{city}` pages | tried in order; a rate from another site than last time is stored without an alert |
| gold | `url` | – | one page instead of `urls` |
| gold | `pattern` | `₹\s*([\d,]+(?:\.\d+)?)\s*per gram for {karat}\s*K gold` | regex on the page text; group 1 = rate. Another site = new `url` + `pattern` |

**Try them** (inside the container):

```sh
docker exec kronos kronos run watch_gold --dry-run
docker exec kronos kronos run watch_domains --dry-run
docker exec kronos kronos run watch_rewards --dry-run
```

**Add a monitor:** copy `internal/watch/gold.go` (+ its test) to `<name>.go`, give it a `Watcher` with `Fetch` (current values), `Show` and `Diff` (what is worth telling; `""` for nothing), add `watch_<name>` to `kronos.yml.example` and `kronos.yml`, rebuild. Storing, comparing, notifying, failure counting and dry runs come from `internal/watch/watch.go`.

---

## Setup

1. **Clone and configure**

   ```bash
   git clone https://gitlab.com/niharokz/kronos.git && cd kronos
   cp kronos.yml.example kronos.yml        # schedules and container paths
   cp .env.example .env                    # host folders, user, time zone
   ```

2. **Host settings in `.env`** (gitignored; `docker compose` reads it for `compose.yml`):

   | Variable | Meaning |
   |---|---|
   | `DATA_PATH` | Base data folder on the host (optional; only used to build the paths below) |
   | `NOTE_PATH` | Host folder of the notes vault, e.g. `${DATA_PATH}/notes` → mounted at `/data/notes` |
   | `KRONOS_BACKUP` | Host folder for `notes_backup`'s archives → mounted at `/data/backups` (keep it outside `NOTE_PATH`) |
   | `KRONOS_SERVER_BACKUP` | Host folder for `server_backup`'s locked archives → `/data/server-backups` |
   | `KRONOS_SAVE_DOCKER`, `KRONOS_SAVE_STATE` | Host folders `server_backup` reads: one folder per service, and what services remember |
   | `KRONOS_BACKUP_PASSWORD` | Locks those archives; at least 7 characters, in single quotes |
   | `PUID`, `PGID` | Owner of the files Kronos writes (`id -u`, `id -g`) |
   | `TZ` | Time zone for the cron schedules and backup file names |
   | `KRONOS_LAT`, `KRONOS_LON`, `KRONOS_PLACE` | Optional: `kshan_weather` fallback place when the phone's `location.md` is missing |
   | `KRONOS_CITY` | City for `watch_gold` (as the rate sites spell it) |

   Nothing host-specific or personal lives in the repo: `compose.yml` only references these variables, and `kronos.yml` uses container paths only. Personal job values reach `kronos.yml` as `${KRONOS_…}` (see [Configuration](#configuration)), so your `kronos.yml` can stay identical to the example. Compose refuses to start if a folder is unset. The host folders must be writable by `PUID:PGID`. `.env` can also be a symlink to a shared homelab `.env` that defines these names. The only secret in `.env` is `KRONOS_BACKUP_PASSWORD`; the Google token lives in `./config/` (gitignored).

3. **Telegram (optional).** Kronos writes messages into `paths.outbox`; a bot that reads that folder sends them. With Omnimo, set its `outbox.dir` to the same folder. Without a bot, messages simply stay in the folder.

4. **Google Calendar (optional, for `calendar_sync`).** Enable the **Google Calendar API**, create an OAuth client of type *Desktop app*, then run once on a machine with a browser:

   ```python
   # pip install google-auth-oauthlib
   from google_auth_oauthlib.flow import InstalledAppFlow
   flow = InstalledAppFlow.from_client_secrets_file(
       "credentials.json", ["https://www.googleapis.com/auth/calendar.readonly"])
   open("token.json", "w").write(flow.run_local_server(port=0).to_json())
   ```

   Put `token.json` in `./config/` (writable by the container user). Every calendar shown in Google Calendar is synced — add *Holidays in …* under *Other calendars* to get holidays; contact birthdays come with your own calendar. Kronos refreshes it automatically. Keep `credentials.json` and `token.json` out of git — both are ignored.
   > In *Testing* mode Google expires refresh tokens after 7 days — publish the app (it can stay unverified) to keep it valid. A log line with `invalid_grant` means the token must be regenerated.

5. **Run**

   ```bash
   docker compose up -d --build
   docker exec kronos kronos check
   docker logs -f kronos
   ```

   `kronos check` validates `kronos.yml`, that every folder is writable, the Google token, the personal values and the Natlas plugin; it exits 1 on a problem.

6. **Before you push** (and in CI): `sh tools/check-public.sh` fails on anything private in tracked files — `.env`, `kronos.yml`, `config/`, keys, tokens, host paths. Put words that must never be published (your city, coordinates, domains) one per line in `.public-deny` (gitignored); the script blocks those too.

---

## Configuration

```yaml
paths:                        # every path a job uses; also exported to scripts as KRONOS_<NAME>
  vault: /data/notes          # absolute; every relative path below lives here
  events: data/event.md
  outbox: data/outbox
  # …

settings:
  tick_seconds: 10            # scheduler resolution
  timeout_seconds: 900        # default per-job timeout
  catch_up_hours: 48          # missed slots within this window run once on start
  alerts: true                # failures → Telegram

natlas: { enabled: true }      # the Natlas tab (see Natlas)

jobs:
  event_update:
    schedule: "55 2 * * *"
    title: Event update       # shown in Natlas
    group: nightly            # Natlas section
    description: "Overdue events → pending today, recurring → next date …"
    natlas: dry               # run | dry | off
    timeout: 300              # optional per-job override
    catch_up: true            # optional (default true)
    skip_if_busy: false       # optional: skip the slot while another job runs
    run_at_start: false       # optional: also run once when Kronos starts
    enabled: true             # optional (default true)
    watch: [data/event.md]    # optional; files or folders, relative = in the vault
    options: { purge_after_days: 365 }  # job-specific settings
```

**Values from `.env`.** Any value may be `${KRONOS_NAME}` or `${KRONOS_NAME:-default}`; Kronos replaces it with that environment variable, which `compose.yml` passes in from `.env` (add a line under `environment:` for a new one). Only `KRONOS_*` names are expanded and only in values, never in keys; an unset variable without a default becomes empty and the job uses its own default. Use block style for such options (`lat: ${KRONOS_LAT}` on its own line) — `{` `}` cannot appear unquoted inside a `{ … }` flow map.

Config changes apply on `docker compose restart kronos`. Code changes need `docker compose up -d --build`. `.env` changes need `docker compose up -d`.

---

## Adding a job

### A Go job — one file + one config entry

```go
// internal/jobs/water_reminder.go
package jobs

import (
	"gitlab.com/niharokz/kronos/internal/job"
	"gitlab.com/niharokz/kronos/internal/outbox"
)

func init() { job.Register("water_reminder", waterReminder) }

// waterReminder sends a Telegram nudge.
func waterReminder(c *job.Ctx) error {
	if err := c.Notify(outbox.Notice, "", c.String("text", "💧 Drink water")); err != nil {
		return err // any error → FAIL log + alert
	}
	c.Log.OK("Reminder sent")
	return nil
}
```

```yaml
# kronos.yml.example and your kronos.yml
  water_reminder:
    schedule: "0 11,16 * * *"
    description: "Water reminder."
    options: { text: "💧 Drink water" }
```

Put its tests in `internal/jobs/water_reminder_test.go`, then `docker compose up -d --build`. Every job gets a `*job.Ctx` with:

| | |
|---|---|
| `c.Log.Info/OK/Skip/Warn(…)` | Log lines (stdout + monthly log file) |
| `c.Path("events")` | A path from `paths:` |
| `c.Int / String / Bool / Strings(key, default)` | This job's `options:` |
| `c.Today`, `c.Now` | Today's date and the run's start time |
| `c.WriteFile`, `c.AppendFile`, `c.Move`, `c.Remove`, `c.MkdirAll` | File changes — atomic, and printed instead of done under `--dry-run` |
| `c.Notify(kind, title, text)` | Telegram via the outbox (`notice`, `alert`, `briefing`) |
| `c.PhoneInbox(id, title, text)` | A card in the phone's Inbox widget (`paths.phone_inbox`) |
| `c` itself | A `context.Context` carrying the timeout — pass it to HTTP calls |

`internal/store` has the YAML helpers the built-in jobs use (`LoadRecords`, `RecordsYAML`, `Get/Set` …), and `internal/dates` the date rules.

### Removing a job

Delete `internal/jobs/<name>.go` and `<name>_test.go`, remove its entry from `kronos.yml.example` and your `kronos.yml`, and rebuild. `go test` (also run by `docker build`) fails if a job is registered but missing from `kronos.yml.example`, or the other way round — so a half-removed job never ships.

### A script job — no rebuild

```yaml
  disk_check:
    schedule: "0 4 * * *"
    description: "Warn when the disk is over 90% full."
    command: ["sh", "/app/scripts/disk_check.sh"]
```

Scripts receive `KRONOS_<PATH>` for every path, `KRONOS_JOB` and `KRONOS_DRY_RUN`; a non-zero exit marks the run `FAIL` (the last stderr lines go into the alert). Send Telegram from a script with `kronos notify "text"`. See `scripts/disk_check.sh.example`.

---

## Command line

Run inside the container (`docker exec kronos kronos …`):

```
kronos run <job> [--dry-run]    run a job now; --dry-run prints the diff and changes nothing
     [--now 'YYYY-MM-DD HH:MM'] pretend it is this time (needs --dry-run)
kronos list [-v]                jobs: status, last run, next run, when (in words, as in Natlas); -v adds cron and description
kronos next [n]                 the next n scheduled runs
kronos health                   PASS/FAIL per job (failed or missed run); exit 1 on FAIL
kronos check                    validate kronos.yml, folders, token, personal values, Natlas plugin; exit 1 on FAIL
kronos jobs                     built-in Go jobs
kronos natlas-plugin            print the Natlas plugin.yml
kronos notify [--kind alert] [--title T] "text"   send a Telegram message (or pipe text in)
kronos version
```

---

## Logging and alerts

Every line goes to `docker logs` and to `<paths.logs>/kronos_YYYYMM.log`:

```
[2026-10-06 02:30:00] [START] [event_update] Update recurring events, overdue events, sorting and closed items.
[2026-10-06 02:30:00] [INFO ] [event_update] Loaded 42 events
[2026-10-06 02:30:00] [ OK  ] [event_update] Saved 42 events
[2026-10-06 02:30:00] [ OK  ] [event_update] Completed
```

Levels: `START INFO OK SKIP WARN FAIL DAEMN`. Every `FAIL` is also queued as a Telegram alert with the real error message. Last-run state is kept in `paths.state` (used by catch-up, `list` and `health`).

---

## Design conventions

- **Safe YAML only** — records are YAML nodes, never built from strings; unknown fields and their order survive.
- **Atomic writes** — temp file + fsync + rename; readers never see half a file.
- **No locks** — any app (Obsidian, the web UI, the bot, Kronos) can edit the data files at any time. Each writer reads, changes and atomically replaces the file within milliseconds.
- **Never write an empty list**, and **never treat an unreadable file as empty**.
- **Deterministic IDs** for anything auto-created, so reruns never duplicate.
- **Copy before remove** — destination first, then source: a crash can duplicate, never lose.
- **No secrets in the repo or the image** — `.env`, `kronos.yml`, `config/`, `scripts/` and any OAuth JSON are gitignored and dockerignored.
- **Least privilege** — non-root user, read-only image filesystem, all Linux capabilities dropped, `no-new-privileges`, no open ports.
- **Strict config** — an unknown key in `kronos.yml` (top level, `settings:`, `natlas:` or a job) is an error, so typos never pass silently.
- **Nothing private in the repo** — `tools/check-public.sh` (CI) blocks tracked secrets, host paths and the words in your `.public-deny`.

---

## Project layout

```
kronos/
├── cmd/kronos/                 CLI: serve, run, list, next, health, check, notify, natlas-plugin
├── integrations/natlas/        the Natlas "Kronos" tab: plugin.yml + CONTRACT.md
├── internal/
│   ├── config/                 kronos.yml
│   ├── scheduler/              cron, startup, daemons, watches, catch-up, timeouts, alerts, run requests, hooks
│   ├── job/                    Register(), Ctx, logger, dry-run diff  ← the plug-in API
│   ├── jobs/                   module "vault jobs": <name>.go + <name>_test.go each
│   ├── backup/                 module "backup": notes_backup (vault → tar.gz), server_backup (settings and keys → locked tar.gz.age)
│   ├── kshan/                  module "Kshan": kshan_weather, kshan_events (+ when.go: dates in draft text)
│   ├── watch/                  module "monitors": engine (watch.go, client.go) + one file per watch_<name>
│   ├── natlas/                 jobs.md / runs.md for the Natlas tab
│   ├── store/                  YAML records, atomic writes, PyYAML-safe values
│   ├── dates/                  date parsing and repeat rules
│   ├── outbox/                 Telegram hand-off (outbox folder)
│   └── state/                  last run per job
├── scripts/                    your script jobs (gitignored; one example)
├── tools/check-public.sh       nothing private in tracked files
├── config/                     Google token.json (gitignored)
├── kronos.yml.example
├── VERSION, CHANGELOG.md
├── Dockerfile
├── compose.yml                 host values from .env
├── .env.example
└── LICENSE                     MIT
```

Tests: `go test ./...` (also run during `docker build`).

---

## License

[MIT](LICENSE) © 2026 niharokz
