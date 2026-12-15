# Contributing to Reclaim

Thanks for helping. Reclaim deletes files on other people's computers, so the bar for safety is high, but the code base is small and easy to work in: one Go package, the standard library only, and a single HTML file for the interface.

## Development setup

You need Windows 10 or 11, [Go](https://go.dev/dl/) 1.24 or newer, and Git.

```powershell
git clone https://github.com/Arvind0099/reclaim.git
cd reclaim
go run . -no-browser -port 8765
```

Then open `http://localhost:8765/` (the console prints the address). Stop it with Ctrl+C or the quit button in the app.

For screenshots, demos and trying out changes without risk, use demo mode. It hides personal items (custom folders, Android emulators, items in the AI tools category and auto-detected app caches) and never deletes, cleans, runs a tool or changes a startup app:

```powershell
go run . -no-browser -port 8765 -demo
```

The interface is `web/index.html`, embedded into the exe with `//go:embed`, so restart `go run .` after changing it.

To test features that need administrator rights, use **Restart as admin** in the app, or start your terminal as administrator.

## Checks

CI runs these on every push and pull request. Please run them before you open a pull request:

```powershell
go vet ./...
gofmt -l .        # must print nothing; fix with: gofmt -w .
go test ./...
```

Tests must only create, change or delete files inside `t.TempDir()`, and every delete-family call in a test must be preceded by `mustBeTemp` (see `helpers_test.go`). Never point a test at a real folder.

A cross-compile for Windows on Arm should also build:

```powershell
$env:GOARCH = "arm64"; go build -o NUL .; Remove-Item Env:GOARCH
```

## Project layout

| File | What it does |
|---|---|
| `main.go` | Flags, the localhost HTTP server and its API, the per-run token, Restart as admin, the update check |
| `cli.go` | The `scan` and `clean` commands and the help text |
| `targets.go` | Every Cleanup item: paths, risk label, note, admin flag, process names |
| `guard.go` | The safety guard (`protectedReason`) that every user-chosen delete must pass |
| `folder.go` | Folder analyzer, duplicate finder and the guarded `deletePaths` |
| `search.go` | Whole-PC search |
| `spacemap.go` | Space map of a drive |
| `startup.go`, `reg.go` | Startup apps and the registry helpers they use |
| `tools.go` | System tools and the weekly scheduled task |
| `settings.go` | Data folder, custom folders and history |
| `fsutil.go` | Fast parallel listing, measuring and deleting |
| `winapi.go`, `drives.go` | Thin wrappers over Windows APIs |
| `web/index.html` | The whole interface |
| `winres/` | Icon, manifest and file details for the exe |

For performance work, these environment variables tune concurrency: `DC_ITEMS` (Cleanup items measured at once, default 8), `DC_WALK` (workers per folder walk, default 8) and `DC_HANDLES` (folder listings open at once, default 32). `DC_DEBUG=1` prints every folder listing that takes longer than a second.

## Adding a cleanup item

New cleanup items are the most useful contribution. Add them to `buildTargets()` in `targets.go`, and follow these rules:

1. **Only regenerable data.** An item must be a cache, log or leftover that the app rebuilds or downloads again by itself. Never user documents, settings, saves, chats or anything that cannot come back. If cleaning it loses something, it must be labeled `data`.
2. **It must pass the guard.** What the item deletes must be allowed by `protectedReason` in `guard.go` (the same check custom folders use). The only exceptions are well-known Windows locations, such as `C:\Windows\Temp`, which must set `Admin: true` and be explained in the pull request.
3. **The right risk label.** `safe`: rebuilt automatically with no visible effect. `caution`: comes back, but costs something (a re-download, a cold boot, lost UI state). `data`: deletes something the user may want.
4. **An honest note.** Say what is kept and what happens after cleaning, for example "Logins and history are kept" or "Downloaded again on the next build (needs internet)".
5. **Detect the app.** Set `Procs` to the app's process names (without `.exe`) so Reclaim can warn when it is running and `clean --safe` can skip it.
6. **Be narrow.** Point at the cache folder, not its parent. Prefer `AgeDays` for folders apps write to constantly, `Filter` for single file patterns, and `Whole: true` only for folders that are safe to remove completely.
7. **Only when installed.** If the item belongs to one app, add it only when that app's folder exists.
8. **Never touch user documents**, even indirectly: no item may point at a profile folder, a OneDrive folder or a drive root.

Then check it by hand: run `go run . -demo` to see it in the list, and test a real clean only in a VM or on a folder you have copied for the purpose.

## Commit messages

Use [Conventional Commits](https://www.conventionalcommits.org/):

```text
feat(cleanup): add Unity editor cache
fix(guard): refuse folders that contain a relocated Documents folder
perf(fsutil): reuse listing buffers
docs: explain the weekly schedule in the README
```

Common types: `feat`, `fix`, `perf`, `refactor`, `test`, `docs`, `build`, `ci`, `chore`. Mark breaking changes with `!` (for example `feat(cli)!: rename --ids`).

Also add a line to the `## [Unreleased]` section of `CHANGELOG.md` for anything users will notice.

## Pull requests

- Keep each pull request focused on one change.
- Fill in the checklist in the pull request template.
- For interface changes, attach screenshots taken with `-demo`, so no personal paths are visible.
- Do not add third-party Go modules: Reclaim uses only the standard library.

## How releases work

Releases are built and published by GitHub Actions (`.github/workflows/release.yml`) when a version tag is pushed:

1. In `CHANGELOG.md`, rename `## [Unreleased]` to the new version with today's date, optionally followed by a codename, and add a fresh empty `## [Unreleased]` above it:

   ```markdown
   ## [Unreleased]

   ## [1.1.0] - 2027-01-20 - Spring cleaning
   ```

   Update the link references at the bottom of the file too.
2. Commit with `chore(release): v1.1.0` and merge it into `main`.
3. Tag and push:

   ```powershell
   git tag -a v1.1.0 -m "Reclaim v1.1.0"
   git push origin v1.1.0
   ```

The workflow then vets and tests the code, builds x64 and ARM64 exes with the version and icon embedded, packages the zips, writes `SHA256SUMS.txt`, creates build provenance attestations, and publishes the release with notes taken from the changelog section. The release is titled "Reclaim v1.1.0 - Spring cleaning" when a codename is given.

Tags with a hyphen, such as `v1.1.0-beta.1`, are published as pre-releases. To rebuild an existing tag, run the **Release** workflow from the Actions tab and enter the tag; an existing release gets its notes and files replaced.
