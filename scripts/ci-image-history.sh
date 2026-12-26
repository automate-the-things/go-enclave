#!/usr/bin/env bash
# ci-image-history.sh <image>...: fails when an image's history or config carries a private address, a runner-provided address (the values ci-mask-lan.sh beside it masks) or a credential's shape, naming the image, the entry and the class, never the value (ci-image-history v2).
set -euo pipefail

if [ $# -eq 0 ]; then
	echo "usage: scripts/ci-image-history.sh <image>..." >&2
	exit 2
fi

octet='(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])'
private="(^|[^0-9.])(10\.$octet|172\.(1[6-9]|2[0-9]|3[01])|192\.168)\.$octet\.$octet([^0-9]|\$)"
credential='(gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{22,}|AKIA[0-9A-Z]{16}|-----BEGIN [A-Z ]*PRIVATE KEY-----|[a-zA-Z][a-zA-Z0-9+.-]*://[^/@[:space:]:]+:[^/@[:space:]]+@)'
# The internal values of this job's environment, one per line, from the
# masking script's ::add-mask:: lines.
mask_lan=$(dirname "$0")/ci-mask-lan.sh
[ -x "$mask_lan" ] || { echo "ci-image-history: no executable $mask_lan beside it" >&2; exit 1; }
internal=$("$mask_lan" | sed -n 's/^::add-mask:://p' | sort -u)

# The line numbers of $1 that carry a runner-provided internal value.
runner_lines() {
	[ -n "$internal" ] || return 0
	{ grep -Fiwn -f <(printf '%s\n' "$internal") <<<"$1" || :; } | cut -d: -f1
}

status=0
for image in "$@"; do
	if ! history=$(docker history --no-trunc --format '{{.CreatedBy}} {{.Comment}}' "$image") ||
		! config=$(docker image inspect --format '{{json .Config}}' "$image"); then
		echo "ci-image-history: cannot read $image" >&2
		exit 1
	fi
	while IFS=: read -r entry _; do
		echo "ci-image-history: $image: history entry $entry carries a private address" >&2
		status=1
	done < <(grep -En "$private" <<<"$history" || :)
	while read -r entry; do
		echo "ci-image-history: $image: history entry $entry carries a runner-provided address" >&2
		status=1
	done < <(runner_lines "$history")
	while IFS=: read -r entry _; do
		echo "ci-image-history: $image: history entry $entry carries a credential" >&2
		status=1
	done < <(grep -En "$credential" <<<"$history" || :)
	if grep -Eq "$private" <<<"$config"; then
		echo "ci-image-history: $image: its config (env, labels, command) carries a private address" >&2
		status=1
	fi
	if [ -n "$(runner_lines "$config")" ]; then
		echo "ci-image-history: $image: its config (env, labels, command) carries a runner-provided address" >&2
		status=1
	fi
	if grep -Eq "$credential" <<<"$config"; then
		echo "ci-image-history: $image: its config (env, labels, command) carries a credential" >&2
		status=1
	fi
done
exit "$status"
