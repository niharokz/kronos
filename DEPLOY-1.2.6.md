# Deploying Kronos 1.2.6

For nimory, from 1.2.5. The live folder is `docker/kronos` in your home folder. Do one step, look at its check, then go on. If a check is wrong, stop: until step 4c the old Kronos keeps running, and [the way back](#6-the-way-back) undoes everything.

- Not between 02:00 and 04:05 (the nightly jobs) and not in the first minutes after a host reboot.
- Use one terminal for all steps: steps 1 and 2 set `NOTES`, `REVIEW` and `SAVE`, and later steps use them.
- No data file changes its format.

## 1. Back up

**1a. Set the folders.** This reads the vault's host folder from the running container. It assumes that the workspace is `workspace/claude`, next to the vault.

```sh
cd ~/docker/kronos
SAVE=~/kronos-1.2.5-backup
NOTES=$(docker inspect kronos --format '{{range .Mounts}}{{if eq .Destination "/data/notes"}}{{.Source}}{{end}}{{end}}')
REVIEW="$(dirname "$NOTES")/workspace/claude/review"
pwd; cat VERSION; ls -d "$NOTES/data" "$REVIEW/kronos-1.2.6.patch"
```

**Check:** the live folder, `1.2.5`, and two paths without an error. If only the patch is not found, set `REVIEW` to the right folder by hand and run the last line again.

**1b. Save the config, the Google token and the old example.** Only you can read the copy.

```sh
(umask 077; mkdir -p "$SAVE"; cp kronos.yml kronos.yml.example config/token.json "$SAVE"/)
ls -l "$SAVE"
```

**Check:** three files, none with size 0. If you do not use Google Calendar there is no `token.json`; that is fine.

**1c. Save the data files that Kronos writes.**

```sh
(umask 077; cd "$NOTES" && tar -czf "$SAVE"/data.tar.gz $(ls -d data/event.md data/event.md.bck data/subscription.md data/calendar.md data/location.md data/finance/inbox/kronos.md data/kronos inbox/daily.md inbox/note.md logs/kronos logs/watch logs/pulse logs/kshan/weather logs/kshan/inbox 2>/dev/null))
tar -tzf "$SAVE"/data.tar.gz | grep -v '/$' | head -n 40
```

**Check:** the list has `data/event.md`, `data/subscription.md`, `data/calendar.md` and `logs/kronos/state.json`.

**1d. Keep the old image.**

```sh
docker tag kronos:local kronos:1.2.5
docker image ls kronos
```

**Check:** the tags `local` and `1.2.5` have the same image ID.

## 2. Bring in the new code

**2a. Copy the patch and test it.** Nothing changes yet.

```sh
cp "$REVIEW/kronos-1.2.6.patch" /tmp/
git apply --check /tmp/kronos-1.2.6.patch && echo fits
```

**Check:** `fits`. Any `error:` line means that the live code is not plain 1.2.5: stop.

**2b. Apply it.**

```sh
git apply /tmp/kronos-1.2.6.patch
cat VERSION; ls -d internal/pulse internal/maps internal/jobs/vault_check.go
```

**Check:** `1.2.6`, two times `No such file or directory` (pulse, maps), and `internal/jobs/vault_check.go`.

## 3. Change kronos.yml

**3a. See if your file is still the 1.2.5 example.**

```sh
diff "$SAVE"/kronos.yml "$SAVE"/kronos.yml.example && echo same
```

If it prints `same`, copy the new example and go to 3c:

```sh
cp kronos.yml.example kronos.yml
```

**3b. Otherwise edit `kronos.yml` by hand.** The comments at the top of `jobs:` (the schedule plan) do not matter to Kronos; copy them from `kronos.yml.example` if you like.

Under `paths:`, delete these four lines:

```yaml
  locations: data/location.md
  maps_inbox: data/kronos/inbox/maps
  daily_logs: logs/kshan/daily
  pulse: logs/pulse
```

Under `jobs:`, delete these five jobs, each with every line below it up to the next job:

```yaml
  untitled_import:
  maps_import:
  maps_export:
  pulse_watch:
  pulse_rollup:
```

`restarted`, old:

```yaml
    description: "Telegram notice that Kronos started, with host uptime (tells a reboot from a restart) and RAM."
```

new:

```yaml
    description: "Telegram notice when Kronos starts after a host reboot (host up for less than 10 minutes), with uptime and RAM."
```

`calendar_sync`, old:

```yaml
    schedule: "15 3 * * *"
```

new:

```yaml
    schedule: "15 3,13 * * *"
```

`nimo_briefing`, old:

```yaml
    description: "Sends the agenda (plus Pulse's brief) to Omnimo, which posts it on Telegram with Nimo's commentary."
```

new:

```yaml
    description: "Sends the agenda to Omnimo, which posts it on Telegram with Nimo's commentary."
```

`watch_domains`, old:

```yaml
    schedule: "35 11 * * *"
```

new:

```yaml
    schedule: "35 11 * * 1"
```

`kshan_events`, old:

```yaml
    schedule: "17,47 * * * *"
```

new:

```yaml
    schedule: "17 * * * *"
    watch: [logs/kshan/events.md]
```

`kshan_weather`, old:

```yaml
    schedule: "20 * * * *"
```

new:

```yaml
    schedule: "20 5-23 * * *"
```

A new job, after `notes_backup` and before `nimo_briefing`:

```yaml
  vault_check:
    schedule: "58 3 * * *"
    title: Vault check
    group: nightly
    description: "After the backup: finds Syncthing conflict copies and data files that are broken or missing. Only reads; reports file names."
    natlas: run
    options: { exclude: [], notify: [telegram, phone], location_file: data/location.md }
```

If Syncthing keeps old versions inside the vault, use `exclude: [.stversions]`: old conflict copies in there would be reported every night.

Leave `settings: tick_seconds: 10` as it is. The 10 seconds that `kshan_events` waits come from it.

**3c. Compare with the new example.**

```sh
diff kronos.yml kronos.yml.example && echo same
```

**Check:** `same`, or only comments and options that you set yourself.

**If a removed job is still in the file:** Kronos starts and runs every other job, but skips that one, and sends one Telegram alert for it at every start (`no Go job is registered as "pulse_watch" … job skipped`). `kronos check` prints `FAIL` for it. A leftover line under `paths:` does nothing. If `vault_check` is missing from the file, it is simply never scheduled.

## 4. Build, start, check

**4a. Build.** The old Kronos keeps running. The build also runs all tests.

```sh
docker compose build > /tmp/kronos-build.log 2>&1; echo "exit $?"
```

**Check:** `exit 0`. If not: `tail -n 40 /tmp/kronos-build.log`.

**4b. Test the new config with the new image, before starting it.**

```sh
docker compose run --rm --no-deps --name kronos-check kronos kronos check > /tmp/kronos-check.log 2>&1; echo "exit $?"
grep -E '^(FAIL|warn)|version' /tmp/kronos-check.log
```

**Check:** `exit 0`, a line with `17 jobs, version 1.2.6`, no `FAIL`.

**4c. Start.**

```sh
docker compose up -d
docker exec kronos kronos version
```

**Check:** `kronos 1.2.6`. No Telegram notice comes, and that is right: the host was not rebooted. Jobs that missed a slot run once now. After 13:15 that includes `calendar_sync`, because its new slot counts as missed.

**4d. See that all 17 jobs are loaded.**

```sh
docker logs kronos > /tmp/kronos-start.log 2>&1
grep -c '\[kronos\] Loaded ' /tmp/kronos-start.log
grep -E 'FAIL|job skipped|disabled' /tmp/kronos-start.log
docker exec kronos kronos list | cut -c1-80
```

**Check:** `17`, no line from the second `grep`, and a list of 17 jobs that starts with `restarted` and ends with `kshan_weather`. The Kronos tab in Natlas shows the same 17. (A job that you switched off yourself counts as `disabled`, not as loaded.)

**4e. Try the phone events.** On the phone, add a draft in Kshan (`e test tomorrow`), wait until it has synced and one minute more, then:

```sh
docker logs --since 5m kronos 2>&1 | grep kshan_events
```

**Check:** a `START` line that ends in `(changed: events.md)` and a line `Imported 1 event(s)`.

## 5. Run vault_check once by hand

**5a. Dry run.** It prints the messages and sends nothing.

```sh
docker exec kronos kronos run vault_check --dry-run
```

**Check:** `No problems`, or a list of file names with two blocks `would send`.

**5b. For real.**

```sh
docker exec kronos kronos run vault_check
```

**Check:** `No problems` and no message, or one Telegram message and one card in Kshan's inbox with the same file names. It tells you again every night until the files are fixed.

## 6. The way back

**6a. Code, config and image.** Start in the live folder. In a new terminal, set `SAVE` first.

```sh
cd ~/docker/kronos
SAVE=~/kronos-1.2.5-backup
git apply -R /tmp/kronos-1.2.6.patch && cat VERSION
cp "$SAVE"/kronos.yml kronos.yml
docker tag kronos:1.2.5 kronos:local
docker compose up -d --no-build --force-recreate
docker exec kronos kronos version
```

**Check:** `1.2.5` twice (the second time with `kronos` before it). If `/tmp` was emptied, copy the patch from the review folder again (step 2a).

**6b. Data.** Not needed: 1.2.5 reads everything that 1.2.6 writes. Only if a data file is damaged, unpack the copy next to the vault and take that one file from it:

```sh
mkdir -p /tmp/kronos-data && tar -xzf "$SAVE"/data.tar.gz -C /tmp/kronos-data
ls -R /tmp/kronos-data | head -n 40
```

**Check:** the saved files are listed. The live vault is unchanged until you copy a file yourself.

## 7. Leftover files (optional)

Kronos 1.2.6 does not read these, and never deletes them. Wait a few days, so that the way back stays complete. A deleted file also disappears from your synced devices. In a new terminal, set `NOTES` again (step 1a).

**7a. Look first.**

```sh
ls -lR "$NOTES/logs/pulse" "$NOTES/data/kronos/inbox/maps" "$NOTES/data/kronos/location.kml"
```

**Check:** in `inbox/maps/`, files outside `done/` were never imported. Import them in Natlas before you delete them. `logs/pulse/` holds your Pulse history and your own `goals.md`.

**7b. Delete what you do not want to keep.** One line each:

```sh
rm -r "$NOTES/logs/pulse"
```

```sh
rm -r "$NOTES/data/kronos/inbox/maps"
```

```sh
rm "$NOTES/data/kronos/location.kml"
```

**Check:** the command from 7a says `No such file or directory` for each one that you deleted, and `docker exec kronos kronos check` still ends without `FAIL`.
