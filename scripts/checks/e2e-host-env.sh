#!/bin/sh
set -u
name=$(basename "$0" .sh)

# Where a test may read the whole host environment: file|regex that opens the function.
cleaners='
e2e/ships_helpers_test.go|^func \(w \*world\) baseEnv\(
e2e/harness_test.go|^func hermeticEnv\(
e2e/deadline_test.go|^func scrubHostAdmiralVars\(
web/e2e/shipEnv.ts|function cleanEnv\(
'

# One line per other allowed use: file|fixed substring of the line|why. No line numbers.
exceptions='
e2e/launchdata_helpers_test.go|for _, kv := range os.Environ() {|runs git only
e2e/faketailscale_whois_test.go|append(os.Environ(), "FAKETS_DIR="+dir)|runs the fake tailscale
e2e/setup_commodore_test.go|append(os.Environ(), "HOME="+w.userHom, identityVarOf|runs a fake harness plugin install
web/e2e/shell.ts|env: { ...process.env, GIT_CONFIG_GLOBAL|runs git only
web/e2e/peek.spec.ts|env: { ...process.env, GIT_CONFIG_GLOBAL|runs git only
'

# The whole process.env, as opposed to one variable read from it.
shapes='os\.Environ\(|process\.env($|[^.A-Za-z0-9_[?])'

# -z ends the path and line number with NUL, which the shell cannot hold, so it becomes \001: a path may hold a colon.
sep=$(printf '\001')
found=$(mktemp) || exit 2
trap 'rm -f "${found:?}"' EXIT
git grep -z -nE "$shapes" -- 'e2e/*.go' 'web/e2e/*.ts' >"$found"
status=$?
[ "$status" -le 1 ] || exit 2
raw=$(tr '\000' '\001' <"$found")
[ -z "$raw" ] && exit 0

# in_cleaner file line: whether that line lies in the file's cleaner function.
in_cleaner() {
	while IFS='|' read -r cfile cstart; do
		[ "$cfile" = "$1" ] || continue
		START=$cstart awk -v n="$2" '
			$0 ~ ENVIRON["START"] { inside = 1 }
			NR == n { found = inside; exit }
			inside && (/^}/ || /^(export )?(func|function) .*}$/) { inside = 0 }
			END { exit !found }
		' "$1" && return 0
	done <<EOF
$cleaners
EOF
	return 1
}

hits=
while IFS= read -r line; do
	file=${line%%"$sep"*}
	rest=${line#*"$sep"}
	number=${rest%%"$sep"*}
	text=${rest#*"$sep"}
	case ${text#"${text%%[![:space:]]*}"} in //* | /\** | '* '* | '*/'* | '*') continue ;; esac
	allowed=
	while IFS='|' read -r efile esub _why; do
		[ -n "$efile" ] || continue
		[ "$efile" = "$file" ] || continue
		case $text in *"$esub"*) allowed=1 ;; esac
	done <<EOF
$exceptions
EOF
	[ -n "$allowed" ] || in_cleaner "$file" "$number" || hits="$hits$file:$number:$text
"
done <<EOF
$raw
EOF

[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "build a child's environment with baseEnv, hermeticEnv or cleanEnv, which drop the host's ADMIRAL_* variables" >&2
printf '%s' "$hits" >&2
exit 1
