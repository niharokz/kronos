# Kronos ⇄ Natlas contract

The Natlas "Kronos" tab and Kronos share files and nothing else: no API, no port, no new
mount. Natlas mounts `${NOTE_PATH}/data` and Kronos mounts `${NOTE_PATH}` at `/data/notes`, so
both see the folder `data/kronos/`:

| File | Natlas path | Kronos path | Written by |
|---|---|---|---|
| `jobs.md` | `kronos/jobs.md` | `<vault>/data/kronos/jobs.md` (`paths.natlas`) | Kronos only |
| `runs.md` | `kronos/runs.md` | `<vault>/data/kronos/runs.md` | Natlas adds requests, Kronos answers |
| `plugin.yml` | `kronos/plugin.yml` | `<vault>/data/kronos/plugin.yml` | Kronos (a copy of `integrations/natlas/plugin.yml`) |

Both are YAML in `.md` files, written atomically (tmp → rename), PyYAML-safe (strings YAML 1.1
would misread are single-quoted). Times are local (`TZ`), `'YYYY-MM-DD HH:MM:SS'`, single-quoted.
Empty values are `''`. Natlas writes its own times as ISO 8601 with the offset
(`'2026-12-24T18:41:10+05:30'`); Kronos reads both.

**The plugin.** Natlas 1.0.4 has a generic `view: jobs` (a scheduler's job list + run requests,
no Kronos code in Natlas). Kronos keeps `data/kronos/plugin.yml` equal to the shipped
`integrations/natlas/plugin.yml` (`natlas.plugin: true`), so Natlas loads the tab from its data
folder as soon as `natlas.yml` lists `kronos`, and the phone app finds it in the synced folder.

## 1. `jobs.md` (read-only in Natlas)

```yaml
# Kronos jobs for Natlas — written only by Kronos (read-only in Natlas). …
updated: '2026-12-24 18:40:05'   # when Kronos last wrote the file
kronos: 1.2.6                    # Kronos version
jobs:
  - id: calendar_sync
    …
```

One record per job in `kronos.yml`, in its order (the run order), switched-off jobs included.

| Field | Type | Meaning |
|---|---|---|
| `id` | text | the job name (`kronos.yml` key); unique |
| `title` | text | short name (`title:`, else the name with spaces) |
| `group` | text | `start`, `nightly`, `morning`, `monitors`, `phone` or `other` |
| `description` | text | one line: what the job does |
| `schedule` | text | in words: `daily 03:55`, `hourly at :10`, `daily 09:40, 15:40, 21:40`, `hourly at :20, 05:20–23:20`, `every 30 min, 08:00–22:59`, `Mon 11:35`, `1 Jan 03:45`, `at start`, `on request`; `, at start` / `, on change` appended when it also runs then |
| `cron` | text | the schedule as written (`55 3 * * *`, `@startup`) |
| `enabled` | bool | false = switched off in `kronos.yml` |
| `natlas_run` | bool | Natlas may send a request (its Run now / Dry run buttons are enabled) |
| `natlas_mode` | text | `run` (real and dry runs), `dry` (dry runs only: a real request is refused) or `off` |
| `next_run` | time | next scheduled slot; `''` for start-up / on-request jobs and while queued |
| `last_run` | time | start of the last real run; `''` = never |
| `last_status` | text | `ok`, `fail`, `skip` (ran, nothing to do), `running`, `never` |
| `last_ok` | time | start of the last successful real run |
| `duration_s` | number | seconds the last real run took (1 decimal) |
| `last_error` | text | the last failure's message (`''` after a success); may span lines |
| `log_tail` | text | up to 40 log lines of the last real run, literal block (`|-`), secrets redacted |
| `updated` | time | when this job's record last changed |

`natlas_mode` is the job's `natlas:` (default `natlas.default`), and `off` for switched-off,
start-up and daemon jobs; `natlas_run` is false exactly when the mode is `off`. Natlas 1.0.4 has
one "runnable" switch for both buttons, so on a `dry` job its Run now button is enabled and Kronos
refuses the real run with a note.

Kronos rewrites the file at start, when a job starts (`running`) and when it ends, and only when
something besides the time changed. Dry runs never change `jobs.md` (their result is in `runs.md`).
Syncthing conflict copies of `jobs.md` are deleted (Kronos is its only writer).

**Redaction** (`log_tail`, `last_error`, `summary`): `Bearer …`, `access_token` / `refresh_token` /
`id_token` / `client_secret` / `password` / `api_key` / `secret` / `token` / `authorization` values,
`?key=` / `token=` / `sig=` / `code=` query values, and 32+ character key-like strings become `«redacted»`.

## 2. `runs.md` (shared)

```yaml
# Kronos run requests from Natlas: Natlas adds queued requests, Kronos answers. …
updated: '2026-12-24 18:41:12'
type: kronos-runs
runs:
  - id: calendar-sync
    job: calendar_sync
    dry_run: false
    status: done
    source: natlas
    requested: '2026-12-24T18:41:10+05:30'
    note: ''
    started: '2026-12-24 18:41:15'
    finished: '2026-12-24 18:41:17'
    duration_s: 1.6
    summary: 'calendar.md: 214 events from 4 calendars'
    log_tail: |-
      …
```

Kronos creates the file at start when it is missing (`runs: []`). Natlas adds the first record
to an empty flow list in flow style; Kronos rewrites the list in block style on its next write.

### 2.1 What Natlas writes — a new request

Natlas 1.0.4 (`view: jobs`, plugin `jobs.request`) adds one record per tap, at the start of the list:

| Field | Value |
|---|---|
| `id` | from the job (`id_from: job`, slugified): `calendar-sync`, then `calendar-sync-2` … — unique in the file, but reused once old records are gone |
| `job` | a job `id` from `jobs.md` |
| `dry_run` | `true` or `false` (YAML bool) |
| `status` | `queued` |
| `source` | `natlas` |
| `requested` | now, ISO 8601 with offset (`'2026-12-24T18:41:10+05:30'`); `'YYYY-MM-DD HH:MM:SS'` is accepted too |
| the Kronos fields of §2.2 | `null` (Natlas writes every field of the collection) |

A request is identified by `id` **and** `requested`, so a reused id is a new request. Natlas does
not change a request after creating it (the runs collection has no actions; its form is not used).

### 2.2 What Kronos writes

| Field | Meaning |
|---|---|
| `status` | see §3 |
| `note` | plain-words reason for `refused` / `expired`, or why a queued request waits; `''` otherwise |
| `started`, `finished` | times of the run (`finished` also for refused/expired) |
| `duration_s` | seconds the run took |
| `summary` | the run's last OK/SKIP/WARN/FAIL message (a skip reads `skipped: …`) |
| `log_tail` | up to 40 log lines of this run, redacted |

Kronos changes only these fields and only on records it handles; it keeps every other field,
record, top-level key and comment, and never sorts.

### 2.3 Rules both sides keep

- **Atomic writes.** Write a temp file in the same folder, then rename. No locks.
- **Kronos checks before it renames.** If `runs.md` changed since Kronos read it (size or mtime),
  Kronos drops its write and starts over with the new file, so a request Natlas just added is never lost.
- **Kronos re-applies its results.** Kronos keeps every request it handled in
  `logs/kronos/natlas_runs.json`; if a Natlas write puts back an old copy of a record, the next
  check (5 s) restores the result. A request is never run twice.
- **Parse failure never wipes.** A `runs.md` that is not valid YAML, has a non-mapping root or a
  `runs:` that is not a list is left as it is: one Telegram alert, then Kronos waits until it parses.
- **Syncthing conflicts.** Records found only in a `runs.sync-conflict-*.md` copy (a request made
  on the phone while the server changed the file) are added to `runs.md`; the copy is deleted.
- **Trimming.** `runs.md` keeps `natlas.keep_runs` (50) records. The oldest finished ones (by
  `requested`) move to `logs/kronos/runs_YYYYMM.md`; queued and running ones are never moved.

## 3. Status flow

```
queued ──► running ──► done      (the job succeeded or had nothing to do)
   │                └─► failed    (the job failed; a real run also alerts on Telegram)
   ├──► refused   (checked at once, see §4)
   └──► expired   (reached Kronos too late)
```

Kronos checks `runs.md` every `natlas.poll_seconds` (5). An accepted request stays `queued`
until the scheduler's single worker starts it (never alongside another job), then `running`.
A real run records the job's state and alerts on failure exactly like a scheduled run; a dry
run writes nothing, records no state and sends no alert. If Kronos restarts during a run the
request becomes `failed` ("Kronos restarted during the run"); accepted requests that had not
started are handed over again.

## 4. Refusals and waiting

Checked when Kronos first sees a request, in this order; each gives `refused` with `note`:

| Rule | note |
|---|---|
| `dry_run` is not a bool | `dry_run must be true or false` |
| a Kronos field (`note`, `started`, …) is filled | `field X is written by Kronos, not by Natlas` |
| any other unknown field is filled | `unexpected field X: only dry_run can be chosen` |
| `source` is not `natlas` | `source must be natlas` |
| `requested` missing or not a time | `requested is missing or not a time ('YYYY-MM-DD HH:MM:SS' or ISO 8601)` |
| first seen more than `natlas.expire_minutes` (15) after `requested` | status **`expired`**: `reached Kronos N min after it was made (limit 15 min); ask again` |
| unknown job | `unknown job "x"` |
| switched off / not loaded | `the job is switched off in kronos.yml` / `the job is not loaded` |
| start-up or daemon job | `this job runs at start or always; it cannot be started on request` |
| `natlas: off` | `Natlas may not start this job` |
| `natlas: dry` and `dry_run: false` | `only a dry run is allowed from Natlas (the job deletes or moves data)` |
| the job is running or queued (scheduled or another request) | `the job is already running or queued` |
| `natlas.max_queued` (5) requests already waiting | `5 requests are already waiting; try again later` |

**Nightly hold.** A request accepted inside `natlas.hold` (`02:00-04:05`, the nightly batch)
stays `queued` with `note: waits for the nightly batch (until 04:05)` and starts after it.
Once accepted a request does not expire.

## 5. Settings (`kronos.yml`)

```yaml
paths:
  natlas: data/kronos            # relative to the vault
natlas:
  enabled: true                  # false / no block: no jobs.md, no runs.md
  default: run                   # mode of jobs without natlas:
  hold: '02:00-04:05'
  expire_minutes: 15
  max_queued: 5
  keep_runs: 50
  poll_seconds: 5
  plugin: true                   # keep data/kronos/plugin.yml equal to the shipped one
jobs:
  event_update: { …, natlas: dry }   # run | dry | off
```
