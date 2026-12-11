#!/bin/sh
set -u
name=$(basename "$0" .sh)
lines=$(git grep -nE '^[^#]*(checkouts|FAKE_RECORD_DIR)/\$sess' -- 'e2e/*.sh')
status=$?
[ "$status" -le 1 ] || exit 2
# In each file the reservation has to come before the recording directory is named.
hits=$(printf '%s\n' "$lines" | awk -F: '/mkdir.*checkouts\/\$sess/ { kept[$1] = 1 } /FAKE_RECORD_DIR\/\$sess/ && !kept[$1]')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "mkdir the ship's \$ADMIRAL_HOME/checkouts/\$sess before recording under its name, or a later ship that takes the name finds these markers" >&2
printf '%s\n' "$hits" >&2
exit 1
