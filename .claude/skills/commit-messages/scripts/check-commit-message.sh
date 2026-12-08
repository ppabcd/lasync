#!/usr/bin/env bash
# Checks a commit message against the lansync commit standard (skills/commit-messages/SKILL.md).
# Usage: check-commit-message.sh <file>     (as .git/hooks/commit-msg, git passes the file)
#        echo "feat(auth): ..." | check-commit-message.sh -
set -euo pipefail

readonly TYPES='feat|fix|perf|refactor|test|docs|style|build|ci|chore|revert|sql'
readonly HEADER="^(${TYPES})(\([a-z0-9][a-z0-9_-]*\))?(!)?: [^ ].*$"
readonly MAX_SUBJECT=100  # hard limit; aim for 72 (SKILL.md)
readonly EMPTY_SUBJECTS='^(wip|update|updates|fix|fixes|fix bug|changes|misc|stuff|refactor|codebase)$'

source_file="${1:--}"
message=$(grep -v '^#' "$source_file" | sed -e :a -e '/^\n*$/{$d;N;ba' -e '}')
header=$(printf '%s\n' "$message" | head -n1)

fail() {
  printf 'commit-msg: %s\n  > %s\nSee .claude/skills/commit-messages/SKILL.md\n' "$1" "$header" >&2
  exit 1
}

# Commits git writes itself, and ones about to be squashed, are not judged.
if [[ "$header" =~ ^(Merge|Revert\ \"|fixup!|squash!|amend!) ]]; then
  exit 0
fi

[[ "$header" =~ $HEADER ]] || fail "header must be <type>(<scope>)<!>: <subject>, type one of ${TYPES//|/, }"
breaking="${BASH_REMATCH[3]}"
subject="${header#*: }"

(( ${#header} <= MAX_SUBJECT )) || fail "header is ${#header} characters (max ${MAX_SUBJECT})"
[[ "$subject" != *. ]] || fail "subject ends with a full stop"
shopt -s nocasematch
[[ ! "$subject" =~ $EMPTY_SUBJECTS ]] || fail "subject says nothing about the behaviour that changed"
shopt -u nocasematch

second_line=$(printf '%s\n' "$message" | sed -n '2p')
[[ -z "$second_line" ]] || fail "leave a blank line between the header and the body"

if [[ -n "$breaking" ]] && ! printf '%s\n' "$message" | grep -q '^BREAKING CHANGE: '; then
  fail "a breaking change (!) needs a 'BREAKING CHANGE: <what breaks and how to migrate>' footer"
fi
