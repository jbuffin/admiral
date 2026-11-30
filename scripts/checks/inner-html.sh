#!/bin/sh
set -u
name=$(basename "$0" .sh)
# Markdown goes through the shared renderer only; any other HTML sink is a hole for untrusted text.
raw=$(git grep -nE 'dangerouslySetInnerHTML|(innerHTML|outerHTML)[[:space:]]*=|insertAdjacentHTML\(' -- 'web/src/app' ':!*.test.*')
status=$?
[ "$status" -le 1 ] || exit 2
hits=$(printf '%s\n' "$raw" | grep -vE 'dangerouslySetInnerHTML=\{\{[[:space:]]*__html:[[:space:]]*(renderMarkdown|renderRestrictedMarkdown|renderRestrictedInline|approvalMarkdown)\(' | grep -v '^$')
[ -z "$hits" ] && exit 0
printf '%s: %s\n' "$name" "render markdown with renderMarkdown (web/src/app/markdown.ts) and never assign HTML directly" >&2
printf '%s\n' "$hits" >&2
exit 1
