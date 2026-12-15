package main

// The list of things Disk Cleaner can clean. The browser only ever sends an
// item ID; the paths below are the only ones the Cleanup tab can touch.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Target struct {
	ID, Cat, Name, Note, Risk string
	Paths                     []string
	Admin, Whole, Bin         bool
	AgeDays                   int
	Filter, Cmd               string
	Procs                     []string
}

func (t *Target) age() time.Duration { return time.Duration(t.AgeDays) * 24 * time.Hour }

// Size measures the target, all paths in parallel.
func (t *Target) Size() int64 {
	if t.Bin { // every drive's Recycle Bin (only your own part without admin)
		var s int64
		for _, d := range listDrives() {
			bin := d.Root + `$Recycle.Bin`
			for _, e := range readDir(bin) {
				s += sizeOf(filepath.Join(bin, e.Name()), 0, "")
			}
		}
		return s
	}
	res := make(chan int64, len(t.Paths))
	for _, p := range t.Paths {
		go func(p string) { res <- sizeOf(p, t.age(), t.Filter) }(p)
	}
	var s int64
	for range t.Paths {
		s += <-res
	}
	return s
}

// Clean deletes what the target describes.
func (t *Target) Clean() {
	if t.Bin {
		emptyRecycleBin()
		return
	}
	if t.Cmd == "gomod" {
		if goExe, err := exec.LookPath("go"); err == nil {
			exec.Command(goExe, "clean", "-modcache").Run()
			return
		}
	}
	done := make(chan struct{}, len(t.Paths))
	for _, p := range t.Paths {
		go func(p string) {
			defer func() { done <- struct{}{} }()
			if !exists(p) {
				return
			}
			switch {
			case t.Whole:
				removeTree(p)
			case t.Filter != "":
				for _, e := range readDir(p) {
					if ok, _ := filepath.Match(t.Filter, e.Name()); ok && !e.IsDir() {
						removeFile(filepath.Join(p, e.Name()))
					}
				}
			case t.AgeDays > 0:
				removeOlder(p, t.age(), 3)
			default:
				clearDir(p)
			}
		}(p)
	}
	for range t.Paths {
		<-done
	}
}

var verRe = regexp.MustCompile(`-\d+\.\d+\.\d+.*$`)

func subdirs(dir string) []Entry {
	var out []Entry
	for _, e := range readDir(dir) {
		if e.IsDir() {
			out = append(out, e)
		}
	}
	return out
}

func modTime(p string) time.Time {
	if fi, err := os.Stat(p); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

func versionKey(s string) []int {
	var out []int
	for _, part := range strings.Split(s, ".") {
		n, err := strconv.Atoi(strings.TrimRightFunc(part, func(r rune) bool { return r < '0' || r > '9' }))
		if err != nil {
			break
		}
		out = append(out, n)
	}
	return out
}

func versionLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func titleCase(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func buildTargets() []*Target {
	L, R, U := os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA"), os.Getenv("USERPROFILE")
	var list []*Target
	add := func(t Target) { list = append(list, &t) }
	j := filepath.Join

	// Windows
	add(Target{ID: "win-temp", Cat: "Windows", Name: "User temp files", Paths: []string{os.Getenv("TEMP")}, AgeDays: 1, Risk: "safe", Note: "Temp files older than 1 day. Anything recent or in use is kept."})
	add(Target{ID: "win-systemp", Cat: "Windows", Name: "Windows temp files", Paths: []string{`C:\Windows\Temp`}, AgeDays: 1, Admin: true, Risk: "safe", Note: "System temp files older than 1 day."})
	add(Target{ID: "win-update", Cat: "Windows", Name: "Windows Update downloads", Paths: []string{`C:\Windows\SoftwareDistribution\Download`}, Admin: true, Risk: "safe", Note: "Setup files for updates that are already installed."})
	add(Target{ID: "win-do", Cat: "Windows", Name: "Delivery Optimization cache", Paths: []string{`C:\Windows\ServiceProfiles\NetworkService\AppData\Local\Microsoft\Windows\DeliveryOptimization\Cache`}, Admin: true, Risk: "safe", Note: "Update pieces shared with other PCs."})
	add(Target{ID: "win-wer", Cat: "Windows", Name: "Error reports", Paths: []string{j(L, `Microsoft\Windows\WER\ReportArchive`), j(L, `Microsoft\Windows\WER\ReportQueue`), `C:\ProgramData\Microsoft\Windows\WER\ReportArchive`, `C:\ProgramData\Microsoft\Windows\WER\ReportQueue`}, Risk: "safe", Note: "Old crash reports (system ones need admin)."})
	add(Target{ID: "win-dumps", Cat: "Windows", Name: "App crash dumps", Paths: []string{j(L, "CrashDumps")}, Risk: "safe", Note: "Memory dumps written when apps crash."})
	add(Target{ID: "win-thumbs", Cat: "Windows", Name: "Thumbnail cache", Paths: []string{j(L, `Microsoft\Windows\Explorer`)}, Filter: "thumbcache_*.db", Risk: "safe", Note: "Explorer rebuilds thumbnails automatically."})
	add(Target{ID: "win-inet", Cat: "Windows", Name: "Internet cache", Paths: []string{j(L, `Microsoft\Windows\INetCache`)}, Risk: "safe", Note: "Cache used by Windows web components."})
	add(Target{ID: "win-shader", Cat: "Windows", Name: "GPU shader cache", Paths: []string{j(L, "D3DSCache"), j(L, `NVIDIA\DXCache`), j(L, `NVIDIA\GLCache`), j(L, `AMD\DxCache`), j(L, `AMD\DxcCache`), j(L, `Intel\ShaderCache`)}, Risk: "safe", Note: "Rebuilt automatically; games may stutter briefly once."})
	add(Target{ID: "win-cbs", Cat: "Windows", Name: "Windows servicing logs", Paths: []string{filepath.Join(os.Getenv("SystemRoot"), `Logs\CBS`), filepath.Join(os.Getenv("SystemRoot"), `Logs\DISM`)}, AgeDays: 7, Admin: true, Risk: "safe", Note: "Old CBS/DISM log files and log archives. The current log is kept."})
	add(Target{ID: "win-bin", Cat: "Windows", Name: "Recycle Bin (all drives)", Bin: true, Risk: "caution", Note: "Permanently deletes everything in the Recycle Bin on every drive."})
	add(Target{ID: "gpu-installers", Cat: "Windows", Name: "Graphics driver installer leftovers", Paths: []string{`C:\NVIDIA`, `C:\AMD`, filepath.Join(os.Getenv("ProgramData"), `NVIDIA Corporation\Downloader`)}, Risk: "safe", Note: "Extracted NVIDIA/AMD driver setup files. The installed driver is not affected."})

	// Browsers: caches of every profile
	for _, b := range []struct{ id, name, ud, proc string }{
		{"chrome", "Chrome", j(L, `Google\Chrome\User Data`), "chrome"},
		{"edge", "Edge", j(L, `Microsoft\Edge\User Data`), "msedge"},
		{"brave", "Brave", j(L, `BraveSoftware\Brave-Browser\User Data`), "brave"},
	} {
		if !exists(b.ud) {
			continue
		}
		ps := []string{j(b.ud, "GrShaderCache"), j(b.ud, "ShaderCache"), j(b.ud, `Crashpad\reports`)}
		for _, prof := range subdirs(b.ud) {
			if prof.Name() == "Default" || strings.HasPrefix(prof.Name(), "Profile ") {
				for _, s := range []string{"Cache", "Code Cache", "GPUCache", `Service Worker\CacheStorage`, `Service Worker\ScriptCache`} {
					ps = append(ps, j(b.ud, prof.Name(), s))
				}
			}
		}
		add(Target{ID: b.id + "-cache", Cat: "Browsers", Name: b.name + " cache", Paths: ps, Procs: []string{b.proc}, Risk: "safe", Note: "Cached web files for every profile. Logins, history and bookmarks are kept."})
	}
	var ff []string
	for _, p := range subdirs(j(L, `Mozilla\Firefox\Profiles`)) {
		ff = append(ff, j(L, `Mozilla\Firefox\Profiles`, p.Name(), "cache2"))
	}
	if len(ff) > 0 {
		add(Target{ID: "firefox-cache", Cat: "Browsers", Name: "Firefox cache", Paths: ff, Procs: []string{"firefox"}, Risk: "safe", Note: "Cached web files. Logins and history are kept."})
	}

	// Local AI model stores (only shown when present). Desktop AI apps built on
	// Electron are picked up by the automatic app-cache detection below.
	if ol := j(U, `.ollama\models`); exists(ol) {
		add(Target{ID: "ollama-models", Cat: "AI apps", Name: "Ollama models", Paths: []string{ol}, Procs: []string{"ollama"}, Risk: "data", Note: "Downloaded local AI models. They must be pulled again to use them."})
	}
	if hf := j(U, `.cache\huggingface`); exists(hf) {
		add(Target{ID: "hf-cache", Cat: "AI apps", Name: "Hugging Face cache", Paths: []string{hf}, Risk: "caution", Note: "Downloaded models and datasets. They download again when a program needs them."})
	}

	// Editors
	for _, ed := range []struct{ id, name, data, ext, proc string }{
		{"vscode", "VS Code", j(R, "Code"), j(U, `.vscode\extensions`), "code"},
		{"cursor", "Cursor", j(R, "Cursor"), j(U, `.cursor\extensions`), "cursor"},
		{"windsurf", "Windsurf", j(R, "Windsurf"), j(U, `.windsurf\extensions`), "windsurf"},
	} {
		if !exists(ed.data) {
			continue
		}
		d := ed.data
		add(Target{ID: ed.id + "-cache", Cat: "Editors", Name: ed.name + " cache & logs", Paths: []string{j(d, "Cache"), j(d, "Code Cache"), j(d, "CachedData"), j(d, "CachedExtensionVSIXs"), j(d, "CachedProfilesData"), j(d, "GPUCache"), j(d, "Crashpad"), j(d, "logs")}, Procs: []string{ed.proc}, Risk: "safe", Note: "Rebuilt automatically. Settings and extensions are kept."})
		add(Target{ID: ed.id + "-ws", Cat: "Editors", Name: ed.name + " workspace history", Paths: []string{j(d, `User\workspaceStorage`), j(d, `User\History`)}, Procs: []string{ed.proc}, Risk: "caution", Note: "Per-project UI state and local file history. Settings are kept."})
		groups := map[string][]string{}
		for _, e := range subdirs(ed.ext) {
			if verRe.MatchString(e.Name()) {
				k := verRe.ReplaceAllString(e.Name(), "")
				groups[k] = append(groups[k], j(ed.ext, e.Name()))
			}
		}
		var old []string
		for _, g := range groups {
			if len(g) > 1 {
				sort.Slice(g, func(a, b int) bool { return modTime(g[a]).After(modTime(g[b])) })
				old = append(old, g[1:]...)
			}
		}
		if len(old) > 0 {
			add(Target{ID: ed.id + "-oldext", Cat: "Editors", Name: ed.name + " old extension versions", Paths: old, Whole: true, Procs: []string{ed.proc}, Risk: "safe", Note: fmt.Sprintf("%d outdated extension folders. The current versions are kept.", len(old))})
		}
	}

	// Developer caches
	dev := func(id, name, note, risk string, paths ...string) {
		add(Target{ID: id, Cat: "Developer caches", Name: name, Paths: paths, Risk: risk, Note: note})
	}
	dev("dev-npm", "npm cache", "Packages are downloaded again when needed.", "safe", j(L, "npm-cache"))
	dev("dev-pnpm", "pnpm store", "Packages are downloaded again when needed.", "safe", j(L, "pnpm"), j(L, "pnpm-store"))
	dev("dev-yarn", "Yarn cache", "Packages are downloaded again when needed.", "safe", j(L, `Yarn\Cache`))
	dev("dev-pip", "pip cache", "Packages are downloaded again when needed.", "safe", j(L, `pip\cache`))
	dev("dev-uv", "uv cache", "Packages are downloaded again when needed.", "safe", j(L, `uv\cache`))
	dev("dev-gobuild", "Go build cache", "Rebuilt on the next go build.", "safe", j(L, "go-build"))
	add(Target{ID: "dev-gomod", Cat: "Developer caches", Name: "Go module cache", Paths: []string{j(U, `go\pkg\mod`)}, Cmd: "gomod", Risk: "caution", Note: "Modules are downloaded again on the next build (needs internet)."})
	add(Target{ID: "dev-gradle", Cat: "Developer caches", Name: "Gradle cache", Paths: []string{j(U, `.gradle\caches`)}, Procs: []string{"studio64", "java"}, Risk: "safe", Note: "Downloaded again on the next Gradle build. Close Android Studio first."})
	dev("dev-maven", "Maven repository", "Downloaded again on the next build (needs internet).", "caution", j(U, `.m2\repository`))
	dev("dev-nuget", "NuGet packages", "Downloaded again on the next restore (needs internet).", "caution", j(U, `.nuget\packages`))
	dev("dev-cargo", "Cargo registry cache", "Crates are downloaded again when needed.", "safe", j(U, `.cargo\registry\cache`))
	dev("dev-jadx", "JADX decompile cache", "Rebuilt when you reopen a project.", "safe", j(L, `skylot\jadx\cache`))
	dev("dev-bun", "Bun cache", "Packages are downloaded again when needed.", "safe", j(U, `.bun\install\cache`))
	dev("dev-deno", "Deno cache", "Modules are downloaded again when needed.", "safe", j(L, "deno"))
	dev("dev-composer", "Composer cache", "Packages are downloaded again when needed.", "safe", j(L, `Composer`))
	dev("dev-pub", "Dart / Flutter pub cache", "Packages are downloaded again on the next 'pub get' (needs internet).", "caution", j(L, `Pub\Cache`))
	dev("dev-java", "Java Web Start cache", "Rebuilt automatically.", "safe", j(U, `AppData\LocalLow\Sun\Java\Deployment\cache`))
	dev("dev-electron", "Electron / node-gyp downloads", "Build tool downloads, fetched again when needed.", "safe", j(L, `electron\Cache`), j(L, `electron-builder\Cache`), j(L, "node-gyp"))

	// Android
	avdRoot := os.Getenv("ANDROID_AVD_HOME")
	if avdRoot == "" {
		avdRoot = j(U, `.android\avd`)
	}
	emu := []string{"qemu-system-x86_64", "qemu-system-aarch64", "emulator", "studio64"}
	var avds []Entry
	for _, e := range subdirs(avdRoot) {
		if strings.HasSuffix(e.Name(), ".avd") {
			avds = append(avds, e)
		}
	}
	if len(avds) > 0 {
		var snaps []string
		for _, a := range avds {
			snaps = append(snaps, j(avdRoot, a.Name(), "snapshots"))
		}
		add(Target{ID: "android-snap", Cat: "Android", Name: "Emulator quick-boot snapshots", Paths: snaps, Procs: emu, Risk: "safe", Note: "Emulators cold-boot once next time. Apps and data inside them are kept. Close the emulator first."})
		for _, a := range avds {
			n := strings.TrimSuffix(a.Name(), ".avd")
			add(Target{ID: "avd-" + n, Cat: "Android", Name: "Emulator: " + strings.ReplaceAll(n, "_", " "), Paths: []string{j(avdRoot, a.Name()), j(avdRoot, n+".ini")}, Whole: true, Procs: emu, Risk: "data",
				Note: "Deletes this virtual phone, its snapshots and everything installed on it. Last used " + modTime(j(avdRoot, a.Name())).Format("2 Jan 2006") + "."})
		}
	}
	add(Target{ID: "android-cache", Cat: "Android", Name: "Android tools cache", Paths: []string{j(U, `.android\cache`)}, Risk: "safe", Note: "Rebuilt automatically."})
	var oldStudio []string
	for _, base := range []string{j(L, "Google"), j(R, "Google")} {
		var dirs []string
		for _, e := range subdirs(base) {
			if strings.HasPrefix(e.Name(), "AndroidStudio") {
				dirs = append(dirs, j(base, e.Name()))
			}
		}
		if len(dirs) > 1 {
			sort.Slice(dirs, func(a, b int) bool { return modTime(dirs[a]).After(modTime(dirs[b])) })
			oldStudio = append(oldStudio, dirs[1:]...)
		}
	}
	if len(oldStudio) > 0 {
		add(Target{ID: "android-oldstudio", Cat: "Android", Name: "Old Android Studio data", Paths: oldStudio, Whole: true, Procs: []string{"studio64"}, Risk: "safe", Note: "Caches and settings of older Android Studio versions. Your current version is kept."})
	}

	// Apps
	add(Target{ID: "app-reqable", Cat: "Apps", Name: "Reqable captures", Paths: []string{j(R, `Reqable\capture`)}, Procs: []string{"reqable"}, Risk: "data", Note: "Saved network captures are deleted."})
	add(Target{ID: "app-idm", Cat: "Apps", Name: "IDM temp download parts", Paths: []string{j(R, `IDM\DwnlData`)}, Procs: []string{"idman"}, Risk: "caution", Note: "Unfinished downloads must restart."})
	add(Target{ID: "app-telegram", Cat: "Apps", Name: "Telegram media cache", Paths: []string{j(R, `Telegram Desktop\tdata\user_data`), j(R, `Telegram Desktop\tdata\emoji`)}, Procs: []string{"telegram"}, Risk: "safe", Note: "Media downloads again when you open it."})
	add(Target{ID: "app-discord", Cat: "Apps", Name: "Discord cache", Paths: []string{j(R, `discord\Cache`), j(R, `discord\Code Cache`), j(R, `discord\GPUCache`)}, Procs: []string{"discord"}, Risk: "safe", Note: "Rebuilt automatically."})
	add(Target{ID: "app-spotify", Cat: "Apps", Name: "Spotify cache", Paths: []string{j(L, `Spotify\Storage`), j(L, `Spotify\Data`)}, Procs: []string{"spotify"}, Risk: "caution", Note: "Music streams again; offline songs may need re-downloading."})
	if steam := j(os.Getenv("ProgramFiles(x86)"), "Steam"); exists(steam) {
		add(Target{ID: "app-steam", Cat: "Apps", Name: "Steam web & shader caches", Paths: []string{j(L, `Steam\htmlcache`), j(steam, `appcache\httpcache`), j(steam, `steamapps\shadercache`), j(steam, "dumps"), j(steam, "logs")}, Procs: []string{"steam"}, Risk: "safe", Note: "Store page cache, crash dumps and pre-compiled shaders. Games re-compile shaders on next launch."})
	}
	var updaters []string
	for _, e := range subdirs(L) {
		if strings.HasSuffix(strings.ToLower(e.Name()), "-updater") {
			updaters = append(updaters, j(L, e.Name()))
		}
	}
	if len(updaters) > 0 {
		add(Target{ID: "app-updaters", Cat: "Apps", Name: "Downloaded app updates", Paths: updaters, Risk: "safe", Note: fmt.Sprintf("Installer files left behind by %d self-updating apps.", len(updaters))})
	}

	// Chromium/Electron apps detected automatically (Slack, Teams, Notion, Figma, Postman, ...)
	covered := map[string]bool{"code": true, "cursor": true, "windsurf": true, "discord": true, "google": true, "microsoft": true,
		"bravesoftware": true, "mozilla": true, "spotify": true, "telegram desktop": true, "npm-cache": true, "steam": true, "packages": true}
	chromium := []string{"Cache", "Code Cache", "GPUCache", "DawnCache", "DawnGraphiteCache", "DawnWebGPUCache", "GrShaderCache", "ShaderCache", `Service Worker\CacheStorage`, `Service Worker\ScriptCache`, `Crashpad\reports`}
	seen := map[string]bool{}
	detect := func(dir, label string) {
		if !exists(j(dir, "Code Cache")) && !exists(j(dir, "GPUCache")) {
			return
		}
		var ps []string
		for _, c := range chromium {
			ps = append(ps, j(dir, c))
		}
		id := "auto-" + strings.ToLower(strings.NewReplacer(" ", "-", `\`, "-").Replace(label))
		if seen[id] {
			return
		}
		seen[id] = true
		add(Target{ID: id, Cat: "App caches", Name: label + " cache", Paths: ps, Procs: []string{strings.ToLower(strings.ReplaceAll(filepath.Base(dir), " ", ""))}, Risk: "safe", Note: "Web cache of this app (detected automatically). Rebuilt when the app runs; your data is kept."})
	}
	for _, base := range []string{R, L} {
		for _, app := range subdirs(base) {
			if covered[strings.ToLower(app.Name())] {
				continue
			}
			dir := j(base, app.Name())
			detect(dir, app.Name())
			for _, sub := range subdirs(dir) { // Vendor\App layout
				detect(j(dir, sub.Name()), app.Name()+" "+sub.Name())
			}
		}
	}
	for _, sub := range []string{`Microsoft\Teams`, `Microsoft\Edge WebView`} { // known Microsoft Electron apps
		detect(j(R, sub), strings.ReplaceAll(sub, `\`, " "))
	}

	// Old JetBrains IDE versions (settings and caches of versions you no longer use)
	for _, base := range []string{j(L, "JetBrains"), j(R, "JetBrains")} {
		byProduct := map[string][]string{}
		for _, e := range subdirs(base) {
			n := e.Name()
			k := strings.TrimRightFunc(n, func(r rune) bool { return r == '.' || (r >= '0' && r <= '9') })
			if k != n && k != "" {
				byProduct[k] = append(byProduct[k], j(base, n))
			}
		}
		for prod, dirs := range byProduct {
			if len(dirs) < 2 {
				continue
			}
			sort.Slice(dirs, func(a, b int) bool { return modTime(dirs[a]).After(modTime(dirs[b])) })
			id := "old-jb-" + strings.ToLower(prod)
			if base == j(R, "JetBrains") {
				id += "-roaming"
			}
			add(Target{ID: id, Cat: "Old app versions", Name: "JetBrains " + prod + " old versions", Paths: dirs[1:], Whole: true, Risk: "safe", Note: "Data of older " + prod + " versions. The newest one is kept."})
		}
	}

	// Your own folders (added in the app)
	for _, c := range loadSettings().Custom {
		if customReason(c.Path, c.Days) != "" {
			continue // re-checked every scan, in case settings.json was edited by hand
		}
		t := Target{ID: c.ID, Cat: "Custom", Name: c.Name, Paths: []string{c.Path}, AgeDays: c.Days, Risk: "data", Note: "Everything inside " + c.Path}
		if c.Days > 0 {
			t.Risk, t.Note = "caution", fmt.Sprintf("Items in %s not changed for %d days", c.Path, c.Days)
		}
		add(t)
	}

	// Old versions kept by self-updating apps (Squirrel: GitKraken, MongoDB Compass, Discord, ...)
	for _, app := range subdirs(L) {
		base := j(L, app.Name())
		if !exists(j(base, "Update.exe")) {
			continue
		}
		var vers []string
		for _, e := range subdirs(base) {
			if strings.HasPrefix(e.Name(), "app-") {
				vers = append(vers, e.Name())
			}
		}
		if len(vers) < 2 {
			continue
		}
		sort.Slice(vers, func(a, b int) bool { return versionLess(versionKey(vers[b][4:]), versionKey(vers[a][4:])) })
		var old []string
		for _, v := range vers[1:] {
			old = append(old, j(base, v))
		}
		add(Target{ID: "old-" + app.Name(), Cat: "Old app versions", Name: titleCase(app.Name()) + " old versions", Paths: old, Whole: true, Procs: []string{strings.ToLower(app.Name())}, Risk: "safe",
			Note: "Keeps the current version (" + vers[0][4:] + "). Older copies are only used for rollback."})
	}
	return list
}
