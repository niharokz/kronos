package backup

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// howToOpen lies beside the archives: whoever finds them must know how to open one.
const howToOpen = `# How to open these backups

Kronos (job server_backup) writes one file every night: server_DATE_TIME.tar.gz.age
It is a tar.gz locked with a password, in the open format "age" (https://age-encryption.org).

The password is KRONOS_BACKUP_PASSWORD in the server's .env. That file is inside the backup,
so the password must also be kept in another place. Without it nobody can open these files.
After a password change, older files still need the old password.

## Linux

    sudo apt install age
    mkdir restored
    age -d server_DATE_TIME.tar.gz.age | tar -xz -C restored

## Windows

Get age from https://github.com/FiloSottile/age/releases, then in the folder with the file:

    age.exe -d -o backup.tar.gz server_DATE_TIME.tar.gz.age
    mkdir restored
    tar -xzf backup.tar.gz -C restored

Read README.md in the opened folder first. Delete the opened folder afterwards: it holds
passwords and keys in plain text.
`

// parts explains the folders the shipped compose.yml mounts below paths.server.
var parts = map[string]string{
	"docker": "The services: `.env` with all passwords, compose files, settings and keys",
	"state":  "What services remember, such as logins to other sites",
}

// serverReadme is README.md in the archive.
func serverReadme(now time.Time, st *serverStats, keep int) string {
	var b strings.Builder
	fmt.Fprintf(&b, `# Server backup of %s

**This folder holds passwords and keys in plain text. Delete it when you are done.**

Kronos makes it every night (job server_backup): it copies the .env files, passwords, keys
and small settings of the server, locks them with the password from .env and opens the file once to prove it is good.
`, now.Format("2 January 2006, 15:04"))
	if keep > 0 {
		fmt.Fprintf(&b, "Files older than %d days are deleted.\n", keep)
	}
	b.WriteString("\n## What is in it\n\n| Folder | Files | Size | What |\n|---|---|---|---|\n")
	names := make([]string, 0, len(st.parts))
	for n := range st.parts {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "| `%s` | %d | %s | %s |\n", n, st.parts[n].files, size(st.parts[n].raw), parts[n])
	}
	b.WriteString("\n## What could not be saved\n\n")
	if len(st.missing) == 0 {
		b.WriteString("Nothing is missing.\n")
	}
	for _, m := range st.missing {
		fmt.Fprintf(&b, "- %s\n", m)
	}
	b.WriteString(`
## What is never in it

- Notes, photos, music and documents.
- The apps' code: it is on the Git servers.
- Databases and Docker volumes, such as a photo server's albums and faces.
- The system itself: /etc, installed packages, SSH keys.

## A new server, step by step

1. Install Debian and Docker and create the same user.
2. Clone the projects from Git, then lay the saved docker/ folder over them. Check the paths in .env.
3. Copy state/ back to where .env says it was.
4. Bring back notes, photos and documents from the devices that have them.
5. Start the services one by one: docker compose up -d in each folder, the web server and tunnel last.

To get one file back, open the archive and copy just that file.
`)
	return b.String()
}
