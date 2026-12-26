// Package kshan holds Kronos's jobs for Kshan, the phone's widget app (module "kshan").
// Kshan replaced RahiOS; its vault folder is logs/kshan/ (daily logs, inbox, events).
//
//	events.go    kshan_events  – Kshan's `e` drafts (logs/kshan/events.md) → data/event.md
//	when.go      reads a date and a time out of a draft's text ("dentist fri 5pm")
//
// Kronos never writes the phone's own files (daily logs, events.md, config.md).
// Messages for the phone go to paths.phone_inbox.
package kshan
