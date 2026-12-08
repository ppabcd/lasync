---
name: versioning
description: lansync versions and releases — SemVer from commit types, vX.Y.Z annotated tags with release notes, where the version is written (Go core, Mac Info.plist, Windows csproj). Use when cutting a release, tagging or deciding what version a change gets.
---

# Versioning and releases

## SemVer from the commits

`MAJOR.MINOR.PATCH`, decided by the commits since the last tag (see `commit-messages`):

| Since the last tag there is... | Bump |
|---|---|
| a breaking change (`type!:` / `BREAKING CHANGE:`) | major (minor while `0.x`) |
| a `feat` | minor |
| only `fix` / `perf` | patch |
| only `refactor` `test` `docs` `style` `build` `chore` | no release needed |

The project is `0.x`: a protocol break (new `AppTag`) bumps the minor and the release notes must
say that every device needs the new build.

```
.claude/skills/versioning/scripts/next-version.sh [ref]   # read-only: proposes the tag + notes
```

## Tags

Annotated `vX.Y.Z` tags on `main`, subject `vX.Y.Z: <one-line summary>`, release notes as the
message. Never move or delete a published tag; a bad release is fixed by the next patch.

## Where the version lives

Bump all of them in one `chore(release): vX.Y.Z` commit just before tagging:

| Part | File |
|---|---|
| Go core / CLI | `internal/core/version.go` (`Version`) once it exists, otherwise the tag alone |
| Mac app | `app/mac/Info.plist` `CFBundleShortVersionString` (+ `CFBundleVersion`) |
| Windows app | `app/windows/LaSync.csproj` `<Version>` |

## Release notes

For the people installing it: what changed for users, what they must do (update every device when
the protocol changed, re-pair after a pairing change), and what breaks.

## Release assets

Every release ships its installers, attached to the GitHub release (the user's rule). This is
automatic: pushing the annotated tag runs `.github/workflows/release.yml`, which checks that the
Mac and Windows versions match the tag, builds every asset and publishes the release with the
tag's message as the notes.

| Platform | Built by | Asset |
|---|---|---|
| Mac | `app/mac/build.sh && app/mac/make-dmg.sh` | `LaSync-X.Y.Z-mac.dmg` |
| Windows | `app\windows\build.ps1 -Release` (Inno Setup 6) | `LaSync-X.Y.Z-windows-setup.exe` |
| Linux | `VERSION=X.Y.Z ./scripts/build-cli.sh` | `lansync-X.Y.Z-linux-<arch>.tar.gz` |

```
git tag -a --cleanup=verbatim vX.Y.Z -m "vX.Y.Z: <summary>" -m "<release notes>"   # verbatim keeps ## headings
git push origin vX.Y.Z        # the Release workflow does the rest
```

The workflow also writes `SHA256SUMS` and signs it (`SHA256SUMS.sig`) with the
`UPDATE_SIGNING_KEY` repository secret, so the in-app updater accepts the release; without the
secret the release fails rather than ship unsigned. The key's public half is
`internal/update/verify.go` `PublicKey`; the private half is kept offline by the maintainer.
Version numbers reach the core with `-ldflags -X lansync/internal/core.Version=…` (build scripts).

If the workflow cannot run, build the same assets by hand, create the release as a draft, attach
all of them, and only then publish it.
