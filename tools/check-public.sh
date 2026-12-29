#!/bin/sh

#
#       ███╗   ██╗██╗██╗  ██╗ █████╗ ██████╗ ███████╗
#       ████╗  ██║██║██║  ██║██╔══██╗██╔══██╗██╔════╝
#       ██╔██╗ ██║██║███████║███████║██████╔╝███████╗
#       ██║╚██╗██║██║██╔══██║██╔══██║██╔══██╗╚════██║
#       ██║ ╚████║██║██║  ██║██║  ██║██║  ██║███████║
#       ╚═╝  ╚═══╝╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚═╝  ╚═╝╚══════╝
#       DRAFTED BY [https://nih.ar] ON 24-12-2026
#       SOURCE [check-public.sh] LAST MODIFIED ON 29-12-2026
#

# Fails if the repo would publish something private: tracked secrets or personal config,
# host paths, keys or tokens. Extra words to block (your city, coordinates, domains) go one
# per line in .public-deny (gitignored). Run before pushing; the checks before a version goes live run it too.
set -eu
cd "$(git rev-parse --show-toplevel)"
fail=0
bad() { echo "check-public: $*" >&2; fail=1; }

for f in $(git ls-files); do
  case "$f" in
    .env.example|kronos.yml.example|scripts/*.example|config/.gitkeep) ;;
    .env|.env.*|kronos.yml|kronos.yml.*|config/*|scripts/*|*.pem|*.key|*token.json|*credentials.json|*client_secret*|.public-deny)
      bad "tracked file must not be public: $f" ;;
  esac
done

files=$(git ls-files | grep -v '^tools/check-public.sh$' || true)
[ -n "$files" ] || exit "$fail"
check() { # pattern, message
  hits=$(printf '%s\n' "$files" | xargs grep -nIE -- "$1" 2>/dev/null || true)
  [ -z "$hits" ] || bad "$2:
$hits"
}
check '/home/[a-z]|/Users/[A-Za-z]|[A-Za-z]:\\\\(Users|Downloads|workspace)' "host path"
check '-----BEGIN [A-Z ]*PRIVATE KEY-----' "private key"
check '(glpat|ghp|gho|github_pat)_[A-Za-z0-9_]{16,}|AKIA[0-9A-Z]{16}|ya29\.[A-Za-z0-9_-]{20,}|GOCSPX-[A-Za-z0-9_-]{10,}' "token"
check '"(refresh_token|client_secret|access_token)" *: *"[^"]{8,}' "OAuth secret"

if [ -f .public-deny ]; then
  while IFS= read -r word; do
    case "$word" in ''|'#'*) continue ;; esac
    hits=$(printf '%s\n' "$files" | xargs grep -nIiF -- "$word" 2>/dev/null || true)
    [ -z "$hits" ] || bad "blocked word '$word':
$hits"
  done < .public-deny
fi

[ "$fail" -eq 0 ] && echo "check-public: ok"
exit "$fail"
