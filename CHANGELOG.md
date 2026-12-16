# Changelog

All notable changes to Reclaim are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.2.0] - 2026-12-16 - Side by side

Everything at once: a new interface, scans that run side by side, and answers instead of only numbers. Updating is recommended for everyone: several fixes below make the cleanup rules safer.

### Added

- **Overview with a smart scan.** Measures the cleanup items, maps the drives you choose, and analyzes Downloads with its duplicates, all at the same time. The results are cards that open the matching page.
- **Several scans at once.** Any number of folder analyses and searches run side by side and stay open as tabs (the last eight of each). **Activity** lists everything that is running, with progress and a Stop button. Scans, searches, comparisons and cleanups can all be stopped; a stopped scan shows what it read and says that it is incomplete.
- **Treemap** in the Space map, colored by the file type that fills each folder.
- **Worth a look:** the Space map lists developer leftovers, old installers, huge files, big files untouched for a year, folders that grew this week and empty folders, without reading the disk again. Virtual disks, AI models and Outlook data are flagged.
- **Free space over time:** a chart per drive, from one measurement a day.
- **A last look before deleting.** Reclaim counts the selected items again, so the dialog shows what is really there. It warns when items are in OneDrive, because deleting them here deletes them from the cloud and your other devices too. Online-only files are marked in Folders and Search.
- **Protected folders** in Settings: nothing in them is ever deleted, on any page, by the schedule or from the command line.
- **Never clean** for single cleanup items.
- Deletes from the Space map, Folders and Search are listed in **History** too.
- **Audit log** of every delete and refusal, every tool run, and every changed startup app, schedule and protected folder, and **export** of every list to CSV or JSON.
- **Automatic cleanup** daily, weekly or monthly at a time you choose. Reclaim warns when the task points to an exe that no longer exists.
- **Scan speed:** Gentle, Balanced or Maximum.
- **Duplicates:** choose the smallest file size and which copy to keep (newest, oldest or shortest path). Hard links are recognized. Selecting every copy of a file needs an extra confirmation, and a copy is only deleted while another one is still there.
- **Command palette** (Ctrl+K), and `/` to jump to the filter of a page.
- **Command line:** `drives`, `analyze`, `dups`, `search`, `history` and `audit`, all with `--json`.
- **Cleanup items:** Windows crash dumps, Vivaldi and Opera caches, Microsoft Teams, Adobe media and Epic Games Launcher caches, vcpkg, pre-commit, test browsers (Playwright, Puppeteer, Cypress) and settings of old Android Studio versions.
- **Tools:** shortcuts to where new content is saved and to the space used by restore points.

### Changed

- New layout with a sidebar, redesigned dark and light themes, and file type colors that were checked for color blindness. The layout adapts down to phone width.
- The page reconnects by itself when Reclaim is started again.
- Starting Reclaim a second time opens the copy that is already running.
- The page is served with a strict Content-Security-Policy.
- Settings of old IDE versions are labeled Caution instead of Safe.
- `C:\inetpub` and `C:\PerfLogs` are protected. `inetpub` is often empty, but Windows security updates rely on it.

### Fixed

- **Age limits used a file's own date.** A file downloaded or unpacked today with an old date could be cleaned as "old". The date it arrived on this PC counts now, and a new file inside an old folder keeps the folder.
- **Old app versions** could remove the current version of an app on a beta channel (such as 3.4.9-beta1). Pre-release versions are now compared correctly, and nothing is offered when the newest version can't be told for sure.
- **Emulator quick-boot snapshots** also removed snapshots you saved yourself. Only the automatic quick-boot snapshot is cleaned now.
- **Internet cache** also removed attachments opened from classic Outlook. They are left alone now.
- A permanent delete that only half succeeds, because a file is in use, is reported as partly deleted, with the space it freed. Before, it looked as if nothing had happened.
- A damaged settings file no longer counts as empty. Reclaim deletes nothing until the file is repaired or reset.
- Closing Reclaim during a delete waits until it is written to the history.
- Searching empty folders ignored the name you typed.
- Cleanup items and their sizes now both skip linked folders, so the size shown is what is freed.
- Something deleted on one page stayed in the results of the Folders and Search pages.
- Deleting an "empty" folder that was filled after the scan is refused.
- The pnpm item also removed globally installed packages, and the Deno item more than its cache. Both are limited to caches now.
- Cleanup locations were assumed to be on C:. They follow the Windows environment variables now.
- A cleanup item that crashed could stop the whole app.
- Search totals were too low when there were more results than are kept.

## [1.1.0] - 2026-12-15 - Wide angle

The Space map becomes a place to clean, not just to look: select on any level, delete, go back, and map several drives and folders together.

### Added

- **Space map: select and delete.** Tick folders and big files on any level while you move between folders, or select a whole folder at once. The selection is kept as you navigate; a selected folder includes everything inside it, and folders show how much is selected inside them. **Show selected** lists every item with its folder. Delete to the Recycle Bin or permanently; the map updates without a rescan.
- **Space map: Back and Up buttons.** Folder moves go into the browser history, so the browser's Back button, Alt+← and the mouse back button work too. Backspace goes back, Alt+↑ goes up.
- **Space map: several drives and folders at once.** Pick any mix of drives (C:, D:, USB drives), OneDrive, your user folders or any folder, and map them together under one view. A folder inside another chosen location is only counted once.
- **Space map: file types.** "What fills this folder" breaks any folder down by type; click a type to list its biggest files anywhere inside.
- **Space map: biggest files anywhere below** a folder, not only directly in it.
- **Search: all drives at once.** Drives are searched in parallel.
- **Shift-click** ticks a range in the Folders, Search and Space map lists, and clicking anywhere on a file row ticks it.

### Changed

- The delete confirmation shows each item's name with its folder underneath, and warns when an item may be too big for the Recycle Bin (Windows then asks, possibly behind the browser).

## [1.0.0] - 2026-12-15 - First light

The first public release: a fast, safe disk cleanup and space analyzer for Windows 10 and 11, in a single portable exe.

### Added

- **Cleanup tab** that measures about 50 known locations in parallel and cleans the ones you select:
  - Windows: user and system temp files (older than 1 day), Windows Update downloads, Delivery Optimization cache, error reports, app crash dumps, thumbnail cache, Internet cache, GPU shader caches (DirectX, NVIDIA, AMD, Intel), old CBS/DISM servicing logs, graphics driver installer leftovers, and the Recycle Bin of every drive.
  - Browsers: Chrome, Edge and Brave caches for every profile, and the Firefox cache. Logins, history and bookmarks are kept.
  - AI tools: local model stores such as Ollama and Hugging Face caches, and caches of AI desktop apps.
  - Editors: VS Code, Cursor and Windsurf caches and logs, workspace history, and outdated extension versions.
  - Developer caches: npm, pnpm, Yarn, pip, uv, Go build and module caches, Gradle, Maven, NuGet, Cargo, Bun, Deno, Composer, Dart / Flutter pub, JADX, Java Web Start, Electron and node-gyp downloads.
  - Android: emulator quick-boot snapshots, individual emulators, the Android tools cache and data of old Android Studio versions.
  - Apps: Discord, Spotify, Steam and Telegram caches, unfinished IDM download parts, Reqable captures, and installers left behind by self-updating apps.
  - Chromium and Electron app caches, detected automatically.
  - Old versions kept by self-updating (Squirrel) apps and data of old JetBrains IDE versions.
  - Your own folders, cleaned completely or only of items older than 7, 30 or 90 days.
- Risk labels on every item: **Safe**, **Caution** and **Deletes data**, a one-click "Select all safe", filters and a live disk-space bar.
- Detection of running apps, so you can close them before cleaning their caches. Files in use are always skipped.
- **Folders tab**: analyze any folder or drive by size, see the largest files, a breakdown by file type and items older than a year, filter by name, age and size.
- **Duplicate finder** that compares contents (same size, then a hash of the first 4 MB, then a full hash) and marks the newest copy in each set to keep.
- **Search tab**: find files and folders anywhere by name (words, wildcards or regular expressions), size, age, type, or empty folders, with presets for huge files, old installers and ISOs, videos, archives, developer junk such as `node_modules`, logs and dumps, empty folders and files changed this week.
- **Space map**: map a whole drive folder by folder, drill down, list big files and sort by what grew in the last 7 days. Read-only.
- **Startup tab**: turn startup apps on or off with the same switch Task Manager uses. Nothing is uninstalled.
- **Tools tab**: create a restore point, analyze and clean the Windows component store (DISM), turn hibernation off or on, see the page file size, schedule a weekly safe cleanup, and open Disk Cleanup, Storage Sense, Installed apps and Optimize drives.
- **History tab**: the last 200 cleanups, with space freed per item, from the app, the command line and the schedule.
- **Settings**: custom cleanup folders, auto / dark / light theme, a switch for animations and background effects, and a manual "Check for updates".
- **Command line**: `Reclaim.exe scan [--json]` and `Reclaim.exe clean --safe | --ids a,b,c` with `--yes`, `--quiet` and `--json`.
- Optional weekly scheduled task, `Reclaim\Weekly safe cleanup`, that cleans only items marked Safe.
- Deletes from the Folders and Search tabs go to the Recycle Bin by default, with an option to delete permanently.
- A safety guard that refuses to delete Windows, program folders, drive roots, boot and system files, the user profile folders themselves, any folder that contains one of these, and Reclaim's own files. Every path is checked as written and as Windows resolves it (8.3 short names, junctions and symbolic links), and NTFS stream suffixes and names ending in a dot or space are refused. Custom cleanup folders must be sub-folders, never a whole profile folder or drive (Downloads is allowed with an age limit).
- A local-only web interface on `127.0.0.1` and `::1` with a random per-run token. Nothing is sent anywhere except the optional update check.
- **Restart as admin** button: administrator rights are only requested when you ask for them.
- Fast native file listing with `FindFirstFileExW` and a bounded worker pool. Online-only OneDrive files are counted as 0 bytes and never downloaded.
- `-demo` mode for screenshots: hides personal items and never deletes or changes anything.
- Windows x64 and ARM64 builds.

[Unreleased]: https://github.com/Arvind0099/reclaim/compare/v1.2.0...HEAD
[1.2.0]: https://github.com/Arvind0099/reclaim/compare/v1.1.0...v1.2.0
[1.1.0]: https://github.com/Arvind0099/reclaim/compare/v1.0.0...v1.1.0
[1.0.0]: https://github.com/Arvind0099/reclaim/releases/tag/v1.0.0
