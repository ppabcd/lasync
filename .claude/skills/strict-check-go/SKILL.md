---
name: strict-check-go
description: Strict code check for the lansync Go code — runs KR001-KR005 (300-line files, 30-line functions, nesting 2, intent names, 3 parameters) plus gofmt/vet/golangci-lint/govulncheck, against a shrink-only baseline. Use after writing or changing Go code and before every commit or MR in a Go project.
---

# Strict check — Go

Machine check of the lansync standard for `.go` files. The rules themselves, and the reasons
for them, are in the `strict-code-rules` skill; read that before writing code, and run this before
you commit.

## Run

From the module root (where `go.mod` lives):

```
go run .claude/skills/strict-check-go/scripts/*.go                     # the gate: exit 0 = clean
go run .claude/skills/strict-check-go/scripts/*.go --init-baseline     # first adoption only
go run .claude/skills/strict-check-go/scripts/*.go --update-baseline   # after fixing findings: lowers, never raises
```

Run it from the repo root (where `go.mod` is). The baseline and config live in `.strict-check/`.

Needs the Go toolchain, standard library only. The files are passed to `go run` explicitly because the go tool refuses import paths that start with a dot (`.claude`); for the same reason `./...` never builds or lints this directory.

Output is `path:line  KRxxx  message`, then `NEW` (over the baseline: fix before committing) and
`FIXED` (lower the baseline) lines, and a summary. Exit 1 means fix something; exit 2 means the check
itself could not run.

## Rules

The same five rules in every language (the limits are the `strict-code-rules` standard):

| Rule | Fails when | Fix |
|---|---|---|
| KR001 | a file is over **300 lines** | split it **by behaviour** (see below) |
| KR002 | a function body is over **30 lines** (nested functions are measured on their own) | extract the steps into named functions |
| KR003 | nesting is deeper than **2** (`else if` / `elif` stay at their `if`'s depth) | guard clauses, early return, extract |
| KR004 | a name says mechanics, not intent: a leading `process/execute/run/handle/do/perform` on a function, or `data/info/temp/tmp/obj/helper(s)/util(s)/manager/stuff/misc` anywhere; **also a file named by a piece number or a generic noun** (`core_1`, `part2`, `utils`, `common`) | rename for what it is for |
| KR005 | more than **3 parameters** (constructors are exempt: their parameters are injected dependencies) | group them into a typed object |

A file that does not parse is reported as KR000 (Go: exit 2 with the parse error); fix that first.

## Splitting a file (KR001)

Split by **behaviour**, never by size. List what the file does, group the parts that change for the
same reason, and give each group a file named after what it does: `source_files`, `measurements`,
`naming`, `baseline`, not `core_1`/`core_2` or `part_a`/`part_b`. The entry point keeps only the
wiring. Imports point one way (entry -> behaviours -> shared types), never in a circle. KR004 fails
a numbered or generic file name, so a mechanical split does not pass.

## The baseline (existing debt)

Old code may keep the findings recorded in `.strict-check/baseline.go.json` (per file and rule),
**never more**. Commit that file.

- First adoption in a repo: `--init-baseline` (refuses when a baseline already exists).
- After fixing findings, the run fails with `FIXED ...` until you run `--update-baseline`, which only
  **lowers** entries. Nothing raises an entry: new code must pass, so fix it, never re-init.
- A file you touch should leave with fewer findings, not the same.

## Silencing one finding

Only with a reason, on the reported line or the line above it, and only when the name or shape is
imposed from outside (a framework hook, a wire protocol, a third-party interface):

```
// strict-rules: ignore KR004 name fixed by the scraper's Tool protocol
```

A bare `ignore KR004` with no reason does not count.

## Excluding paths

Vendored or generated code goes in `.strict-check/config.json` (regexes on the repo-relative path):

```json
{ "exclude": ["^src/components/selia/", "routeTree\\.gen\\.ts$"] }
```

Dependencies, build output and caches are skipped already.

## Go specifics

- `context.Context` and `*testing.T`/`B`/`F`/`testing.TB` are not counted as parameters (Go's
  convention passes them first, as Python passes `self`); `New...` constructors are exempt.
- `Test*`, `Benchmark*`, `Fuzz*`, `Example*` are not judged by KR004.
- Files marked `// Code generated ... DO NOT EDIT.` are skipped; fix their generator.
- Test files are checked: a `_test.go` follows the same limits.

## Project tools

Run the project's own checks too — the strict check does not replace them:

```
gofmt -l .                      # must print nothing
go vet ./... && GOOS=windows go vet ./... && GOOS=linux go vet ./...
go test -race ./core            # unit + in-process two-daemon tests
./scripts/build-cli.sh                  # cross-builds every OS
```

## Before you hand back

1. The strict check exits 0 (no `NEW`, no `FIXED`).
2. The project's linters and tests above are green.
3. Every function you added or touched passes all five rules; do not lean on the baseline for new code.
