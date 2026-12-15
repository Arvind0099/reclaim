<p align="center">
  <img src="docs/banner.svg" alt="Reclaim: fast, safe disk cleanup and space analyzer for Windows" width="100%">
</p>

<p align="center">
  <a href="https://github.com/Arvind0099/reclaim/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/Arvind0099/reclaim?sort=semver&display_name=tag&label=release&color=8b7cff"></a>
  <a href="https://github.com/Arvind0099/reclaim/releases"><img alt="Downloads" src="https://img.shields.io/github/downloads/Arvind0099/reclaim/total?label=downloads&color=22d3ee"></a>
  <a href="https://github.com/Arvind0099/reclaim/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/Arvind0099/reclaim/ci.yml?branch=main&label=CI"></a>
  <a href="LICENSE"><img alt="License: GPL-3.0-or-later" src="https://img.shields.io/badge/license-GPL--3.0--or--later-blue"></a>
  <a href="#download"><img alt="Windows 10 and 11" src="https://img.shields.io/badge/Windows-10%20%7C%2011-0078D4"></a>
  <a href="go.mod"><img alt="Go version" src="https://img.shields.io/github/go-mod/go-version/Arvind0099/reclaim?logo=go&logoColor=white"></a>
</p>

<p align="center">
  <a href="#download">Download</a> &middot;
  <a href="#features">Features</a> &middot;
  <a href="#screenshots">Screenshots</a> &middot;
  <a href="#safety">Safety</a> &middot;
  <a href="#speed">Speed</a> &middot;
  <a href="#command-line">Command line</a> &middot;
  <a href="#faq">FAQ</a>
</p>

**Reclaim** finds the gigabytes that Windows, browsers, developer tools and apps quietly pile up, frees them in seconds, and shows you exactly where the rest of your disk went. It measures about 50 cache locations in a few seconds, labels every item **Safe**, **Caution** or **Deletes data**, and a safety guard keeps every delete you start yourself away from Windows, your programs and your profile folders. Beyond cleanup it analyzes any folder, finds duplicate files by content, searches your whole PC by size and age, maps a whole drive and manages startup apps. It is a single portable exe with no installer and no telemetry, and it is free and open source.

## Download

**[Download the latest release](https://github.com/Arvind0099/reclaim/releases/latest)**

| File | For |
|---|---|
| `Reclaim-vX.Y.Z-windows-x64.zip` | Most PCs (Intel and AMD) |
| `Reclaim-vX.Y.Z-windows-arm64.zip` | Windows on Arm laptops |
| `Reclaim-vX.Y.Z-windows-x64.exe`, `...-arm64.exe` | Just the exe, without README, LICENSE and CHANGELOG |
| `SHA256SUMS.txt` | SHA-256 checksums of every file |

1. Unzip it anywhere (Desktop, Downloads, a USB stick) and run **`Reclaim.exe`**. There is no installer: Reclaim is portable and keeps its own data in `%LOCALAPPDATA%\Reclaim`.
2. A small console window opens, and Reclaim opens in your default browser at `http://localhost:8765/`. It starts scanning right away.
3. Keep the console window open while you use Reclaim. Close it, or click the quit button in the app, to stop.

> [!NOTE]
> Reclaim is not code-signed, so Windows SmartScreen may show **"Windows protected your PC"** the first time. Click **More info**, then **Run anyway**. You can check the file first, as described below.

**Requirements:** Windows 10 or 11 (x64 or ARM64) and a modern browser (Microsoft Edge, which comes with Windows, works). Administrator rights are optional.

<details>
<summary><b>Verify your download</b></summary>

In PowerShell, in the folder you downloaded to, compare the hash with the matching line in `SHA256SUMS.txt` (upper or lower case does not matter):

```powershell
Get-FileHash .\Reclaim-v1.1.0-windows-x64.zip -Algorithm SHA256
```

Every release exe and zip also has a signed build provenance attestation, which proves it was built from this repository by GitHub Actions. With the [GitHub CLI](https://cli.github.com/):

```powershell
gh attestation verify .\Reclaim-v1.1.0-windows-x64.zip --repo Arvind0099/reclaim
```

</details>

## Features

### Cleanup

- Measures about 50 known locations in parallel, every time it starts.
- Every item has a risk label: **Safe** (rebuilt automatically), **Caution** (fine for most people, but read the note: for example, packages are downloaded again, or the Recycle Bin is emptied) or **Deletes data**.
- **Select all safe** picks everything that will not lose data. Filter by name or risk, and open any location in Explorer before cleaning.
- Detects running apps ("Chrome running") so you can close them first. Files in use are always skipped.
- Items that need administrator rights are marked; one click on **Restart as admin** unlocks them.
- A live disk bar shows how much space your selection will free.

| Category | What it cleans |
|---|---|
| Windows | Temp files (older than 1 day), Windows Update downloads, Delivery Optimization cache, error reports, app crash dumps, thumbnail cache, Internet cache, GPU shader caches (DirectX, NVIDIA, AMD, Intel), old CBS / DISM servicing logs, graphics driver installer leftovers, Recycle Bin of every drive |
| Browsers | Chrome, Edge and Brave caches for every profile, Firefox cache. Logins, history and bookmarks are kept |
| AI tools | Local model stores such as Ollama and Hugging Face caches, and caches of AI desktop apps |
| Editors | VS Code, Cursor and Windsurf caches and logs, workspace history, outdated extension versions |
| Developer caches | npm, pnpm, Yarn, pip, uv, Go build and module caches, Gradle, Maven, NuGet, Cargo, Bun, Deno, Composer, Dart / Flutter pub, JADX, Java Web Start, Electron and node-gyp downloads |
| Android | Emulator quick-boot snapshots, individual emulators, Android tools cache, data of old Android Studio versions |
| Apps | Discord, Spotify, Steam and Telegram caches, unfinished IDM downloads, Reqable captures, installers left behind by self-updating apps |
| App caches | Web caches of Chromium and Electron apps, detected automatically |
| Old app versions | Old versions kept by self-updating apps, data of old JetBrains IDE versions. The newest version is always kept |
| Custom | Your own folders: everything inside, or only items older than 7, 30 or 90 days |

Empty items, and items for apps you do not have, are not shown.

### Folders: analyzer and duplicate finder

- Analyze Downloads, Desktop, Documents, Videos, Pictures, Music, your user folder, OneDrive, any drive or any folder you browse to.
- See everything by size, the largest files, a breakdown by type (videos, archives, disk images, installers, documents, images, audio, code) and how much has not been touched in over a year.
- Filter by name, age and size, or click a file type to show only that.
- **Duplicates:** compares file contents, not names. Files over 1 MB are matched by size, then by a hash of the first 4 MB, then by a full hash, so only true copies are shown. The newest copy in each set is marked **Keep**, and **Select all extra copies** selects the rest.
- Deletes go to the Recycle Bin by default, and only items inside the analyzed folder can be deleted.

### Search

- Search all drives at once, one drive or any folder by name (words, wildcards such as `*.iso;*.vhdx`, or a regular expression), size, last-changed date and file type. Find files, folders, both, or empty folders. Drives are searched in parallel.
- One-click presets: huge files (over 1 GB), large files (over 100 MB), old installers and ISOs, videos, archives and disk images, developer junk (`node_modules`, `__pycache__`, `.next`, `.gradle` and more), logs, dumps and temp files, empty folders, and big files changed this week.
- Matching folders such as `node_modules` are measured as a whole instead of searched inside.
- Windows folders are skipped unless you turn on **Include Windows**. Protected results are flagged and cannot be deleted.
- Move results to the Recycle Bin, or delete them permanently.

### Space map

- Map any mix of drives and folders together (C:, D:, a USB drive, OneDrive, Downloads, any folder you pick), then drill down with breadcrumbs, **Back** and **Up**. The browser's Back button, Alt+← and the mouse back button work too.
- **What fills this folder:** a breakdown by file type (videos, disk images, archives, installers, documents, images, audio, code). Click a type to list its biggest files anywhere inside.
- **Big files:** the ones directly in a folder, or the biggest anywhere below it.
- **Written in last 7 days** shows what is growing; sort any folder by **Biggest** or **Growing (7 days)**. Folders it could not read are flagged.
- **Select on any level:** tick folders and big files while you move between folders, or select a whole folder at once. Shift-click ticks a range. The selection bar shows the total, and **Show selected** lists everything with its folder.
- Delete the selection to the Recycle Bin or permanently. The map updates right away, without a rescan. Protected folders (Windows, Program Files, drive roots, profile folders) show a lock and can't be ticked.

### Startup apps

- Lists apps that start with Windows from the Run registry keys (yours, all users, 32-bit) and the Startup folders.
- Turns them off and on with the same switch Task Manager uses. Nothing is deleted or uninstalled, and it can be undone at any time.
- Shows which ones are running and which point to a file that no longer exists.

### Tools

- **Create a restore point** before a big cleanup.
- **Analyze the component store (WinSxS)** and **clean up old Windows updates** with Microsoft's own DISM `/StartComponentCleanup`.
- **Turn hibernation off or on** (shows how big `hiberfil.sys` is) and see the page file size.
- **Clean safe items every week:** adds a Task Scheduler task, `Reclaim\Weekly safe cleanup`, that runs `Reclaim.exe clean --safe --quiet --source schedule` every Sunday at 12:00. Remove it with one click.
- Shortcuts to Windows Disk Cleanup, Storage Sense, Installed apps and Optimize drives.
- Nothing runs on its own: each tool explains what it does and runs only when you click it, with its output shown live.

### History

- Every cleanup from the app, the command line and the weekly schedule: date, space freed, time taken and what each item freed. The last 200 are kept.

### Settings

- **Your own cleanup folders** (screen recordings, exports, build output): clean everything inside, or only items older than 7, 30 or 90 days. They appear in the Cleanup tab under **Custom**.
- **Theme:** Auto (follows Windows), Dark or Light.
- **Animations and background effects** can be switched off. Reclaim also honors your system's reduced-motion setting.
- **Check for updates**, version and data folder.

## Screenshots

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/cleanup.png" alt="Cleanup tab with items grouped by category and risk labels"><br><sub><b>Cleanup:</b> about 50 locations, grouped and labeled by risk</sub></td>
    <td width="50%"><img src="docs/screenshots/folders.png" alt="Folders tab analyzing the Program Files folder"><br><sub><b>Folders:</b> sizes, file types and duplicates</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/search.png" alt="Search tab with presets and results"><br><sub><b>Search:</b> the whole PC by size, age and type</sub></td>
    <td width="50%"><img src="docs/screenshots/map.png" alt="Space map of a drive"><br><sub><b>Space map:</b> where the space goes and what is growing</sub></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/startup.png" alt="Startup apps tab"><br><sub><b>Startup:</b> turn startup apps off, like Task Manager</sub></td>
    <td width="50%"><img src="docs/screenshots/tools.png" alt="Tools tab"><br><sub><b>Tools:</b> restore point, DISM, hibernation, weekly cleanup</sub></td>
  </tr>
</table>

## Safety

Reclaim is built around one rule: it must never delete something you would miss without telling you first.

### What Reclaim will never touch

Every path you pick yourself, in the Folders and Search tabs or as a custom cleanup folder, must pass a guard before anything is deleted. The guard refuses:

| Protected | Examples |
|---|---|
| Windows and program folders, and everything inside them | `C:\Windows`, `C:\Program Files`, `C:\Program Files (x86)`, `C:\ProgramData` |
| Whole drives | `C:\`, `D:\` |
| System files in a drive root | `pagefile.sys`, `hiberfil.sys`, `swapfile.sys`, `bootmgr`, `DumpStack.log` |
| System folders in a drive root | `System Volume Information`, `$Recycle.Bin` and every other `$` folder, `Recovery`, `Boot`, `EFI`, `Config.Msi`, `MSOCache` |
| Your profile folders themselves (what is inside them can be cleaned) | `C:\Users`, every user profile, `AppData` with `Local`, `Roaming` and `LocalLow`, Desktop, Documents, Downloads, Music, Pictures, Videos (also where they were moved to) and the other standard profile folders, OneDrive, your Temp folder |
| Any folder that contains one of the above | a folder that holds a relocated Documents folder, or a copy of Program Files |
| Reclaim itself | the folder with `Reclaim.exe` in it, and `%LOCALAPPDATA%\Reclaim` |
| Anything that is not a full local path | network shares, relative paths, wildcards |
| Path tricks that Windows rewrites | NTFS stream suffixes (`folder::$INDEX_ALLOCATION`), names ending in a dot or space (`C:\Windows.`) |

Every path is checked twice: as written, and as Windows really resolves it, with 8.3 short names expanded (`C:\PROGRA~1`) and junctions and symbolic links followed (`C:\Documents and Settings\you`). A path that reaches a protected folder either way is refused.

Custom cleanup folders follow the same rules, and they cannot be a whole profile folder or drive root: only their sub-folders can be added. The one exception is Downloads with an age limit ("everything older than 30 days").

### More safety nets

- **Fixed cleanup list.** The Cleanup tab can only touch its built-in list of locations (plus your custom folders): the page sends an item ID, never a path. Items inside Windows folders, such as Windows temp files, Windows Update downloads and the Delivery Optimization cache, are marked and need administrator rights.
- **Recycle Bin first.** Deletes from the Folders and Search tabs go to the Recycle Bin unless you switch on **Delete permanently**. If something is too big for the Recycle Bin, Windows asks before deleting it.
- **Folder deletes stay in the folder.** In the Folders tab and the Space map, only items inside the analyzed or mapped folders can be deleted.
- **Clear warnings.** Before cleaning, Reclaim lists which selected items delete data and which apps are still running.
- **Gentle by design.** Files in use are skipped. Temp files changed in the last day, recent servicing logs, and the current version of every app, extension and IDE are kept. Junctions and symbolic links are never followed: deleting one removes only the link.
- **No registry cleaning.** The only registry values Reclaim writes are the startup on/off flags (`StartupApproved`), the same ones Task Manager uses.
- **Administrator rights only on demand.** Reclaim runs as a normal user. **Restart as admin** shows the Windows UAC prompt, and only then do admin-only items and tools become available.
- **Fixed system tools.** The Tools tab can only run its own short list of Windows commands (`Checkpoint-Computer`, DISM, `powercfg`, `schtasks`), and only when you click.
- **Demo mode.** `Reclaim.exe -demo` hides personal items and never deletes or changes anything, which is handy for screenshots and trying it out.

## Speed

Measured on one Windows 11 laptop; your numbers will vary.

| Task | Earlier PowerShell prototype | Reclaim |
|---|---:|---:|
| Cleanup scan of ~50 locations | 9.6 s | **3.4 to 5 s** |
| Analyze a Downloads folder with 57,000 files | 38.7 s | **0.9 to 1.6 s** (about 25 to 40x faster) |
| Size of the Go module cache (47,626 folders, 6 GB) | | **2.2 s**, the same speed as `robocopy /L` |
| Map the whole C: drive (463,000 folders, 2.4 million files) | | **88 s** (up to ~2.5 min when Windows Defender is busy scanning) |
| Find duplicate files in Downloads | | **36 s**: 28 sets of identical files wasting 0.95 GB |

How it is fast:

- **Native listings.** Folders are read with `FindFirstFileExW` (basic info plus large fetch), which returns names, sizes, dates and attributes in one pass, without opening each file.
- **A bounded worker pool.** A fixed number of workers share one queue per walk, with an app-wide cap on open folder handles, so a huge tree cannot starve small ones and the disk is not flooded.
- **No downloads from OneDrive.** Online-only files ("Files On-Demand") use no local space, so they are counted as 0 bytes and never opened.
- **No process per file.** Everything runs inside one Go process using only the standard library.

## How it compares

Compared on Windows 11. Windows' own tools are built in and do their job well; Reclaim covers much more of what apps and developer tools leave behind, and helps you find big files yourself.

| | Reclaim | Disk Cleanup | Storage Sense <sup>1</sup> |
|---|:-:|:-:|:-:|
| Temp files, error reports, thumbnails, Recycle Bin | ✓ | ✓ | ✓ |
| Windows Update leftovers, Delivery Optimization files | ✓ <sup>2</sup> | ✓ | ✓ |
| Previous Windows installation (`Windows.old`) | ✗ <sup>3</sup> | ✓ | ✓ |
| Caches of Chrome, Edge, Brave and Firefox, for every profile | ✓ | ✗ <sup>4</sup> | ✗ |
| Developer caches (npm, pip, Gradle, Go, Cargo, NuGet and more) | ✓ | ✗ | ✗ |
| Editor, app and Electron app caches | ✓ | ✗ | ✗ |
| Old app versions, old IDE data, Android emulator snapshots | ✓ | ✗ | ✗ |
| Your own folders (everything, or files older than N days) | ✓ | ✗ | Downloads only |
| Runs on a schedule | ✓ weekly, Safe items, opt-in | ✗ | ✓ |
| Risk label for every item, running-app detection | ✓ | ✗ | ✗ |
| Folder analyzer by size and file type | ✓ | ✗ | Category totals only |
| Duplicate file finder | ✓ | ✗ | ✗ |
| Search the whole PC by size, age and type | ✓ | ✗ | Some large files <sup>5</sup> |
| Drive map with "what grew this week" | ✓ | ✗ | ✗ |
| Startup apps on / off | ✓ | ✗ | ✗ <sup>6</sup> |
| Command line | ✓ | ✓ `/sageset`, `/sagerun` | ✗ |
| Built into Windows, nothing to download | ✗ | ✓ | ✓ |
| Open source | ✓ GPL-3.0 | ✗ | ✗ |

<sub>
1. Including the <b>Temporary files</b> and <b>Cleanup recommendations</b> pages in Settings &gt; System &gt; Storage.
2. Needs administrator rights. The Tools tab also runs DISM component store cleanup.
3. The Tools tab opens Disk Cleanup for this.
4. Disk Cleanup's "Temporary Internet Files" is the older Windows Internet cache (Reclaim cleans it too), not the caches of modern browsers.
5. Cleanup recommendations lists some large or unused files.
6. Windows has this in Task Manager and in Settings &gt; Apps &gt; Startup. Reclaim uses the same switch.
</sub>

## Command line

Reclaim also works from a terminal, for scripts and for the weekly scheduled cleanup. Run `Reclaim.exe help`:

```text
Reclaim - fast, safe disk cleanup for Windows

Usage:
  Reclaim.exe                      start the app in your browser
  Reclaim.exe scan [--json]        measure every cleanup item and print a table
  Reclaim.exe clean --safe         clean everything marked Safe
  Reclaim.exe clean --ids a,b,c    clean specific items (ids from 'scan')
  Reclaim.exe version              print the version

Clean options:
  --yes      don't ask for confirmation
  --quiet    no output and no questions (for scheduled tasks)
  --json     print the result as JSON

App options:
  -port N        port to listen on (default 8765, localhost only)
  -no-browser    don't open the browser
  -demo          hide personal items and never delete (for screenshots)
```

Examples:

```powershell
# What can be cleaned, biggest first
.\Reclaim.exe scan

# The same as JSON, for scripts
.\Reclaim.exe scan --json > scan.json

# Clean everything marked Safe (asks once)
.\Reclaim.exe clean --safe

# Clean specific items without asking
.\Reclaim.exe clean --ids dev-npm,dev-pip,win-thumbs --yes

# What the weekly scheduled task runs
.\Reclaim.exe clean --safe --quiet --source schedule

# Start the app on another port without opening the browser
.\Reclaim.exe -port 9000 -no-browser
```

- `clean --safe` skips items that need administrator rights when Reclaim is not elevated, and items whose app is running.
- `clean --ids` cleans exactly the items you list (ids come from `scan`), whatever their risk label. Admin-only items are skipped unless the terminal is elevated.
- Every cleanup is recorded in History.
- Exit codes: `0` done (or nothing to clean), `1` cancelled or nothing was cleaned, `2` wrong usage.

## Build from source

You need [Go](https://go.dev/dl/) 1.24 or newer. Reclaim uses only the Go standard library, and the web interface is a single file, `web/index.html`, embedded into the exe with `//go:embed`.

```powershell
git clone https://github.com/Arvind0099/reclaim.git
cd reclaim
go build -trimpath -ldflags "-s -w" -o Reclaim.exe .
```

Set the version shown in the app and add the icon and file details (optional, uses [go-winres](https://github.com/tc-hib/go-winres)):

```powershell
go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --arch amd64,arm64
go build -trimpath -ldflags "-s -w -X main.version=1.1.0" -o Reclaim.exe .
```

Build for Windows on Arm:

```powershell
$env:GOARCH = "arm64"; go build -trimpath -ldflags "-s -w" -o Reclaim-arm64.exe .; Remove-Item Env:GOARCH
```

Run the checks used by CI with `go vet ./...`, `gofmt -l .` and `go test ./...`. See [CONTRIBUTING.md](CONTRIBUTING.md) for more.

## Privacy

- **No telemetry, no analytics, no account.**
- **Local only.** The interface is served from inside the exe on `127.0.0.1` and `::1` only. Requests addressed to any other host name are refused, which blocks DNS-rebinding tricks, and every API call needs a random token that is created fresh each time Reclaim starts, so other websites open in your browser cannot talk to it.
- **One optional network call.** **Check for updates** in Settings asks the GitHub releases API (`api.github.com/repos/Arvind0099/reclaim/releases/latest`) for the latest version, only when you click it. Nothing else is ever sent anywhere, and the page loads no outside fonts, scripts or images.
- **Your data stays on your PC.** Custom folders are saved in `%LOCALAPPDATA%\Reclaim\settings.json` and the cleanup history in `history.json` next to it. Theme and animation choices are kept in your browser's local storage.

## FAQ

<details>
<summary><b>Is it safe?</b></summary>

The Cleanup tab cleans caches and leftovers. **Safe** items are rebuilt automatically, **Caution** items explain what happens (for example, packages are downloaded again), and **Deletes data** items are clearly marked and never picked by **Select all safe**. Everything you delete yourself must pass the [safety guard](#what-reclaim-will-never-touch), and deletes from the Folders and Search tabs go to the Recycle Bin by default. Files in use are skipped. For extra peace of mind, create a restore point from the Tools tab first, or try `Reclaim.exe -demo`, which never deletes anything.

</details>

<details>
<summary><b>Why does it need administrator rights for some items?</b></summary>

Windows temp files, Windows Update downloads, the Delivery Optimization cache, servicing logs and system-wide error reports belong to Windows, so only an administrator can delete them. The same goes for startup apps of all users, restore points, DISM and hibernation. Reclaim starts as a normal user; click **Restart as admin**, accept the Windows UAC prompt, and Reclaim restarts itself with administrator rights on the same address.

</details>

<details>
<summary><b>Recycle Bin or permanent delete?</b></summary>

In the Folders and Search tabs, deletes go to the Recycle Bin, so you can restore them. Switch on **Delete permanently** to free the space right away instead. The Cleanup tab deletes caches directly (that is the point of cleaning them), and the **Recycle Bin (all drives)** item empties the Recycle Bin, which is why it is labeled Caution.

</details>

<details>
<summary><b>Does it work offline?</b></summary>

Yes. Everything runs on your PC. Only **Check for updates** needs the internet. Note that some caches, such as the Go module cache, Maven, NuGet and Dart / Flutter packages, need internet to be downloaded again after cleaning; those items say so and are labeled Caution.

</details>

<details>
<summary><b>Why does it open in my browser?</b></summary>

The interface is a small web page served by Reclaim itself on `localhost`. This keeps Reclaim a single portable exe with no installer and no bundled browser engine. Nothing is hosted online.

</details>

<details>
<summary><b>Why do some OneDrive files count as 0 bytes?</b></summary>

Online-only OneDrive files ("Files On-Demand") are stored in the cloud and use no space on your disk, so Reclaim counts them as 0 bytes. It never opens them, so scanning never downloads anything.

</details>

<details>
<summary><b>SmartScreen or my antivirus warns about Reclaim.exe.</b></summary>

Reclaim is not code-signed, so SmartScreen warns about it until it has a reputation: click **More info**, then **Run anyway**. You can check that your download is genuine with `SHA256SUMS.txt` or `gh attestation verify` (see [Verify your download](#download)), or [build it yourself](#build-from-source).

</details>

<details>
<summary><b>Port 8765 is already in use.</b></summary>

Reclaim tries the next ports up to 8774 by itself, and the console shows the address it uses. To choose a port, run `Reclaim.exe -port 9000`.

</details>

<details>
<summary><b>I moved Reclaim.exe and the weekly cleanup stopped.</b></summary>

The scheduled task points to the exe where it was when you created it. In the Tools tab, remove the schedule and add it again from the new location.

</details>

<details>
<summary><b>How do I uninstall it?</b></summary>

If you turned on the weekly cleanup, remove it in the Tools tab first (or run `schtasks /Delete /TN "Reclaim\Weekly safe cleanup" /F`). Then delete `Reclaim.exe` and the `%LOCALAPPDATA%\Reclaim` folder. Startup apps you turned off stay off until you turn them back on in Task Manager.

</details>

## Contributing

Bug reports, ideas and pull requests are welcome. New cleanup items are a great first contribution: see [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and the safety rules every cleanup item must follow. To report a security problem, please follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## License

Copyright (C) 2026 Reclaim contributors.

Reclaim is free software: you can redistribute it and/or modify it under the terms of the [GNU General Public License](LICENSE), version 3 or (at your option) any later version (`GPL-3.0-or-later`). It is distributed in the hope that it will be useful, but without any warranty.

Reclaim is an independent project and is not affiliated with Microsoft. Windows is a trademark of the Microsoft group of companies.
