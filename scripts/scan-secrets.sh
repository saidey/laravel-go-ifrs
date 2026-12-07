#!/bin/sh
set -eu

if [ "$#" -gt 2 ]; then
    echo "Usage: $0 [base [head]]" >&2
    exit 2
fi

root=$(git rev-parse --show-toplevel)
cd "$root"
head=$(git rev-parse --verify --end-of-options "${2:-HEAD}^{commit}")
if [ "$#" -eq 0 ]; then
    commits=$(git rev-list "$head")
else
    base=$(git rev-parse --verify --end-of-options "$1^{commit}")
    commits=$(git rev-list "$head" --not "$base")
fi

scan_tree() {
    status=0
    git grep -q -i -E --no-textconv -f - "$1" -- <<'PATTERNS' || status=$?
-----BEGIN ([A-Z0-9]+ )*PRIVATE KEY-----
(AKIA|ASIA)[A-Z0-9]{16}
gh[pousr]_[[:alnum:]]{36}|github_pat_[[:alnum:]_]{60,}|glpat-[[:alnum:]_-]{20,}
AIza[[:alnum:]_-]{35}|xox[baprs]-[[:alnum:]-]{10,}|npm_[[:alnum:]]{36}
sk_(live|test)_[[:alnum:]_]{20,}|sk-(proj-|svcacct-)?[[:alnum:]_-]{20,}
eyJ[[:alnum:]_-]{10,}\.eyJ[[:alnum:]_-]{10,}\.[[:alnum:]_-]{10,}
base64:[[:alnum:]+/]{43}=
://[^/@[:space:]]+:[^/@[:space:]]{12,}@
(api[_-]?key|app[_-]?key|client[_-]?secret|access[_-]?token|password)["']?[[:space:]]*[:=][[:space:]]*["']?[[:alnum:]_+./-]{20,}["']
PATTERNS
    case "$status" in
        0)
            echo "Possible secret in commit $1. Match contents suppressed." >&2
            return 1
            ;;
        1) return 0 ;;
        *) return "$status" ;;
    esac
}

# Scan the outgoing snapshot and every outgoing commit, even if a later
# commit deleted the matching content.
scan_tree "$head"
for commit in $commits; do
    if [ "$commit" != "$head" ]; then
        scan_tree "$commit"
    fi
done
echo "Secret scan passed for $head and the selected history."
