#!/bin/sh
set -u
name=$(basename "$0" .sh)
hits=$(git grep -nE '(^|[^A-Za-z_])["'"'"']?timeout["'"'"']?[[:space:]]*[:,}]|\.(setTimeout|slow)\(|setDefault(Navigation)?Timeout\(|(action|navigation)Timeout' -- 'web/e2e')
status=$?
[ "$status" -le 1 ] || exit 2
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "rely on the test's one deadline; fix what shows progress late instead of raising a wait" >&2
printf '%s\n' "$hits" >&2
exit 1
