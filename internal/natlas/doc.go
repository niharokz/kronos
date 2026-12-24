// Package natlas is Kronos's side of the Natlas "Kronos" tab (contract: integrations/natlas/CONTRACT.md).
//
//	contract.go  field names of jobs.md and runs.md, the plugin.yml check
//	schedule.go  cron → human text ("daily 03:55", "hourly at :10")
//	redact.go    hides tokens and passwords in log lines
//	jobs.go      jobs.md: every job, schedule, last result, log tail (written only by Kronos)
//	runs.go      runs.md: Natlas's run requests → checks → the scheduler → results
//	bridge.go    Bridge: ties both files to the scheduler (scheduler.Hooks) and polls runs.md
//
// Files only, no network: Natlas and Kronos share <vault>/data/kronos/. Every write is atomic
// (tmp → rename); runs.md is re-checked just before the rename so a request Natlas adds at
// the same moment is never lost, and Kronos re-applies its own results if a Natlas write
// overwrote them. A runs.md that does not parse is never treated as empty.
package natlas
