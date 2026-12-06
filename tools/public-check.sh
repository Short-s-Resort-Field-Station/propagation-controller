#!/bin/sh
# This repository is public. The shelf cameras live in the private vision
# add-on (docs/ADDONS.md), never here. The check fails when a commit holds a
# camera file, or when any commit in its history ever touched one, so a branch
# that grew out of camera work cannot be merged in either.
#
# CI runs it before every build; .githooks/pre-push runs it before anything
# leaves this machine (turn the hook on once per clone:
#   git config core.hooksPath .githooks).
#
# usage: tools/public-check.sh [commit]     (default HEAD)
set -eu
rev=${1:-HEAD}

# A camera path: the words camera, shelfwatch or (as a word) vision anywhere in
# it. Two files are allowed: the note that points to the add-on and the
# migration that dropped the old camera tables.
camera='camera|shelfwatch|shelfvision|(^|[^a-z])vision'
allowed='^(docs/CAMERAS\.md|internal/storage/migrations/015_drop_camera_tables\.sql)$'

files=$(git ls-tree -r --name-only "$rev" | grep -iE "$camera" | grep -vE "$allowed" || true)

commits=$(git log --format='@%h %s' --name-only "$rev" | awk -v cam="$camera" -v ok="$allowed" '
  /^@/ { c = substr($0, 2); next }
  $0 != "" && tolower($0) ~ cam && $0 !~ ok && !(c in seen) { seen[c] = 1; print "  " c }
')

[ -z "$files" ] && [ -z "$commits" ] && exit 0

echo "public check: $(git rev-parse --short "$rev") carries camera work; it belongs in the private vision add-on." >&2
[ -n "$files" ] && printf 'Camera files in it:\n%s\n' "$(echo "$files" | sed 's/^/  /')" >&2
[ -n "$commits" ] && printf 'Commits in its history that touched camera files:\n%s\n' "$commits" >&2
exit 1
