---
name: commit-messages
description: lansync standard for commit messages and branches — Conventional Commits in English, how to word the subject, when a body is required, breaking changes, attribution. Use whenever you write a commit message or name a branch in this repo.
---

# Commit messages and branches

**English**, Conventional Commits. Older commits with Indonesian subjects stay as they are; every new
commit follows this. Check a message with `scripts/check-commit-message.sh <file>`.

## Format

```
<type>(<scope>)<!>: <subject>

<body: why, and what a reviewer cannot see in the diff>

<footers>
```

### Type

| Type | For | Version bump |
|---|---|---|
| `feat` | a new behaviour a user can notice (app, CLI, protocol) | minor |
| `fix` | a behaviour that was wrong is now right | patch |
| `perf` | same behaviour, faster or lighter | patch |
| `refactor` | same behaviour, better structure | none |
| `test` | tests only | none |
| `docs` | documentation only | none |
| `style` | formatting only (gofmt) | none |
| `build` | build scripts, toolchains, dependencies | none |
| `chore` | anything else that ships nothing | none |
| `revert` | undoes an earlier commit | as the reverted one |

`!` after the type/scope marks a **breaking change** and needs a `BREAKING CHANGE:` footer. In this
project that means: the peer protocol changes so older builds can no longer talk to newer ones
(bump `AppTag`), a CLI command or flag is renamed/removed, or a config/state file format changes
without migration.

### Scope

The area, lowercase: `core`, `sync`, `transfer`, `pairing`, `discovery`, `speedtest`, `link`
(diagnostics, power saving, firewall), `cli`, `mac`, `windows`, `linux`, `deps`. Reuse a scope from
`git log --format=%s -50` before inventing one. Leave it out when the change spans the repo.

### Subject

Says **what the software now does**, in a user's words, not which code moved. Imperative or present
tense, lowercase first word, no full stop, ~72 characters (the hook rejects over 100).

```
feat(pairing): connect devices with a 6-digit code before any transfer
fix(transfer): a folder named "a:b" on a Mac is no longer saved as "b" on Windows
perf(sync): hash only files whose size or mtime changed
feat(windows): turn cable power saving on or off from the app
```

Never `wip`, `update`, `fix bug`, `changes`, `misc`.

### Body

Required for every `feat`, every non-obvious `fix`, every breaking change and every security fix.
Wrap at 72 columns. Say why (symptom, cause), decisions taken and alternatives rejected, and what is
deliberately not done yet. Never paste secrets, keys or certificate private material.

### Footers

```
BREAKING CHANGE: <what breaks and how to migrate>
Co-Authored-By: <name> <email>   # the attribution line the session asks for
```

## Branches

`main` is the only long-lived branch. Work lands there directly from the Mac session or through a
short branch `<type>/<short-kebab-description>` (`feat/pairing`, `fix/windows-drive-letter`).
The Windows session pushes its fixes to `win/<topic>` for review before they reach `main`.
Never force-push `main`.

## Hook

```
ln -sf ../../.claude/skills/commit-messages/scripts/check-commit-message.sh .git/hooks/commit-msg
```
