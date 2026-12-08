#!/usr/bin/env bash
# Proposes the next release tag and its notes from the commits since the last release tag
# (skills/versioning/SKILL.md). Read-only: it creates no tag and pushes nothing.
# Usage: next-version.sh [ref]      (default ref: HEAD; run it on main after the promotion merge)
set -euo pipefail

readonly SEMVER_TAG='^v?[0-9]+\.[0-9]+\.[0-9]+$'
ref="${1:-HEAD}"

# The highest release tag reachable from ref, by version: a repo that dropped the `v` prefix
# (1.10.1 after v1.3.0) still continues from its newest number. Suffixed tags (1.2.3-sec) are
# not releases of their own.
last_tag=$(git tag --merged "$ref" | grep -E "$SEMVER_TAG" \
  | awk '{ stripped = $0; sub(/^v/, "", stripped); print stripped " " $0 }' \
  | sort -t. -k1,1n -k2,2n -k3,3n | tail -n1 | cut -d' ' -f2 || true)
prefix=$([[ -z "$last_tag" || "$last_tag" == v* ]] && echo v || echo "")
version="${last_tag#v}"
version="${version:-0.0.0}"
IFS=. read -r major minor patch <<<"$version"

range="${last_tag:+$last_tag..}$ref"
subjects=$(git log --no-merges --format='%s' "$range")
bodies=$(git log --no-merges --format='%B' "$range")

if [[ -z "$subjects" ]]; then
  echo "No commits since ${last_tag:-the start}; nothing to release." >&2
  exit 1
fi

# Breaking: a `!` before the colon or a BREAKING CHANGE footer. In 0.x it bumps the minor.
if grep -qE '^[a-z]+(\([^)]*\))?!:' <<<"$subjects" || grep -q '^BREAKING CHANGE: ' <<<"$bodies"; then
  if (( major == 0 )); then bump=minor; else bump=major; fi
elif grep -qE '^feat(\([^)]*\))?:' <<<"$subjects"; then
  bump=minor
elif grep -qE '^(fix|perf)(\([^)]*\))?:' <<<"$subjects"; then
  bump=patch
else
  bump=none
fi

case "$bump" in
  major) next="$((major + 1)).0.0" ;;
  minor) next="${major}.$((minor + 1)).0" ;;
  patch) next="${major}.${minor}.$((patch + 1))" ;;
  none)  next="" ;;
esac

section() {
  local title="$1" pattern="$2" lines
  lines=$(grep -E "$pattern" <<<"$subjects" | sed -E 's/^[a-z]+(\(([^)]*)\))?!?: /- \2: /; s/^- : /- /' || true)
  [[ -n "$lines" ]] && printf '\n### %s\n%s\n' "$title" "$lines"
  return 0
}

echo "last release : ${last_tag:-none}"
echo "bump         : $bump"
if [[ -z "$next" ]]; then
  echo "next tag     : none (only refactor/test/docs/style/build/ci/chore since ${last_tag:-the start})"
  exit 0
fi
echo "next tag     : ${prefix}${next}"
echo
echo "## ${prefix}${next}"
section "Breaking changes" '^[a-z]+(\([^)]*\))?!:'
section "Features" '^feat(\([^)]*\))?:'
section "Fixes" '^fix(\([^)]*\))?:'
section "Performance" '^perf(\([^)]*\))?:'
