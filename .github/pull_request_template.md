## What does this change?

<!-- A short description, and the issue it fixes if there is one (for example "Fixes #12"). -->

## Type of change

- [ ] Bug fix
- [ ] New cleanup item
- [ ] New feature or improvement
- [ ] Performance
- [ ] Documentation or CI

## Checklist

- [ ] `go vet ./...` passes
- [ ] `gofmt -l .` prints nothing
- [ ] `go test ./...` passes
- [ ] Tested on Windows (say which version below), both as a normal user and with **Restart as admin** if the change touches admin-only items
- [ ] No new third-party Go modules (Reclaim uses only the standard library)
- [ ] `CHANGELOG.md` has an entry under `## [Unreleased]`
- [ ] UI changes: screenshots attached, taken with `-demo` so no personal paths show

### For new or changed cleanup items

- [ ] It only removes caches or leftovers that are rebuilt or downloaded again automatically, never user documents
- [ ] It has the right risk label: `safe`, `caution` or `data` (Deletes data)
- [ ] The note says what is kept and what happens after cleaning
- [ ] `Procs` lists the app's process names so running apps are detected
- [ ] `Admin: true` is set if the folder needs administrator rights
- [ ] What it deletes passes the guard (`protectedReason` in `guard.go`), or it is a well-known Windows location that sets `Admin: true` and this PR explains why it is safe

## Tested on

<!-- For example: Windows 11 24H2 x64, normal user and admin. -->
