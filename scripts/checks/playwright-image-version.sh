#!/bin/sh
set -u
name=$(basename "$0" .sh)
images=$(git grep -nE '^[^#]*mcr\.microsoft\.com/playwright' -- '.github/workflows')
[ $? -le 1 ] || exit 2
[ -z "$images" ] && exit 0
version=$(sed -nE 's/.*"@playwright\/test": *"[^0-9"]*([^"]*)".*/\1/p' web/package.json) || exit 2
hits=$(printf '%s\n' "$images" | grep -vF "mcr.microsoft.com/playwright:v$version-")
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "make the Playwright image tag match @playwright/test in web/package.json (${version:-not found}); the image holds only its own version's browsers" >&2
printf '%s\n' "$hits" >&2
exit 1
