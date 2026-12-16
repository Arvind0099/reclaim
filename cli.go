package main

// Command-line interface, used for scripting and the weekly scheduled task.

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const cliHelp = `Reclaim - fast, safe disk cleanup for Windows

Usage:
  Reclaim.exe                      start the app in your browser
  Reclaim.exe scan                 measure every cleanup item and print a table
  Reclaim.exe clean --safe         clean everything marked Safe
  Reclaim.exe clean --ids a,b,c    clean specific items (ids from 'scan')
  Reclaim.exe drives               list drives with free space
  Reclaim.exe analyze FOLDER...    what fills one or more folders
  Reclaim.exe dups FOLDER...       find duplicate files
  Reclaim.exe search TEXT          find files and folders by name
  Reclaim.exe history              past cleanups
  Reclaim.exe audit                every deleted item and change, newest first
  Reclaim.exe version              print the version

Every command except clean only reads. All of them accept --json.

Clean options:
  --yes          don't ask for confirmation
  --quiet        no output and no questions (for scheduled tasks)

Analyze, dups, search and audit options:
  --top N        number of rows to print (default 20)
  --min SIZE     smallest file, such as 500KB, 10MB or 1GB
  --in FOLDER    search: where to look (default: your user folder)
  --older DAYS   search: only items not changed for this many days
  --kind KIND    search: files, folders, any or empty (default files)

App options:
  -port N        port to listen on (default 8765, localhost only)
  -no-browser    don't open the browser
  -demo          hide personal items and never delete (for screenshots)
`

// parseSize reads "500KB", "10 mb", "1.5GB" or plain bytes.
func parseSize(s string) (int64, error) {
	u := strings.ToUpper(strings.ReplaceAll(s, " ", ""))
	mult := 1.0
	for _, x := range []struct {
		suffix string
		mult   float64
	}{{"TB", 1 << 40}, {"GB", 1 << 30}, {"MB", 1 << 20}, {"KB", 1 << 10}, {"T", 1 << 40}, {"G", 1 << 30}, {"M", 1 << 20}, {"K", 1 << 10}, {"B", 1}} {
		if strings.HasSuffix(u, x.suffix) {
			u, mult = strings.TrimSuffix(u, x.suffix), x.mult
			break
		}
	}
	n, err := strconv.ParseFloat(u, 64)
	if err != nil || !(n >= 0 && n*mult < 1<<62) {
		return 0, errString("not a size: " + s + " (use for example 500KB, 10MB or 1GB)")
	}
	return int64(n * mult), nil
}

// parseArgs parses flags that may stand before or after the other arguments,
// and returns those.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, bool) {
	var rest []string
	for {
		if fs.Parse(args) != nil {
			return nil, false
		}
		if fs.NArg() == 0 {
			return rest, true
		}
		rest = append(rest, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func printJSON(v any) int {
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	if e.Encode(v) != nil {
		return 1
	}
	return 0
}

func cliError(err error) int {
	fmt.Fprintln(os.Stderr, err)
	return 2
}

func fmtSize(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%d MB", b>>20)
	case b >= 1<<10:
		return fmt.Sprintf("%d KB", b>>10)
	}
	return fmt.Sprintf("%d B", b)
}

func runCLI(args []string) int {
	switch args[0] {
	case "version":
		fmt.Println("Reclaim", version)
		return 0
	case "help", "/?":
		fmt.Print(cliHelp)
		return 0
	case "scan":
		return cliScan(args[1:])
	case "clean":
		return cliClean(args[1:])
	case "drives":
		return cliDrives(args[1:])
	case "analyze":
		return cliAnalyze(args[1:])
	case "dups":
		return cliDups(args[1:])
	case "search":
		return cliSearch(args[1:])
	case "history":
		return cliHistory(args[1:])
	case "audit":
		return cliAudit(args[1:])
	}
	fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], cliHelp)
	return 2
}

type cliItem struct {
	ID      string   `json:"id"`
	Cat     string   `json:"category"`
	Name    string   `json:"name"`
	Risk    string   `json:"risk"`
	Size    int64    `json:"size"`
	Admin   bool     `json:"needsAdmin"`
	Never   bool     `json:"never,omitempty"` // "never clean" is set in the app
	Running []string `json:"running,omitempty"`
}

func scanItems(a *App) []cliItem {
	a.Scan()
	procs := runningProcs()
	never := loadSettings().Never
	var out []cliItem
	for _, t := range a.order {
		it := cliItem{ID: t.ID, Cat: t.Cat, Name: t.Name, Risk: t.Risk, Size: a.items[t.ID].Size, Admin: t.Admin, Never: slices.Contains(never, t.ID)}
		for _, p := range t.Procs {
			if procs[strings.ToLower(p)] {
				it.Running = append(it.Running, p)
			}
		}
		out = append(out, it)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	return out
}

func cliScan(args []string) int {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, ok := parseArgs(fs, args); !ok {
		return 2
	}
	a := newApp(false)
	t0 := time.Now()
	items := scanItems(a)
	if *asJSON {
		return printJSON(map[string]any{"items": items, "ms": time.Since(t0).Milliseconds()})
	}
	var total, safe int64
	fmt.Printf("\n  %-26s %-9s %10s  %s\n", "ID", "RISK", "SIZE", "NAME")
	for _, it := range items {
		if it.Size <= 0 {
			continue
		}
		total += it.Size
		if it.Risk == "safe" && !it.Never {
			safe += it.Size
		}
		note := ""
		if it.Never {
			note = "  (never clean)"
		}
		if it.Admin && !a.admin {
			note += "  (needs admin)"
		}
		if len(it.Running) > 0 {
			note += "  (" + strings.Join(it.Running, ", ") + " running)"
		}
		fmt.Printf("  %-26s %-9s %10s  %s%s\n", it.ID, it.Risk, fmtSize(it.Size), it.Name, note)
	}
	fmt.Printf("\n  Reclaimable: %s   Safe: %s   Scanned in %.1fs\n\n", fmtSize(total), fmtSize(safe), time.Since(t0).Seconds())
	return 0
}

func cliClean(args []string) int {
	fs := flag.NewFlagSet("clean", flag.ContinueOnError)
	safe := fs.Bool("safe", false, "clean every item marked Safe")
	ids := fs.String("ids", "", "comma-separated item ids")
	yes := fs.Bool("yes", false, "don't ask")
	quiet := fs.Bool("quiet", false, "no output, no questions")
	asJSON := fs.Bool("json", false, "print JSON")
	source := fs.String("source", "cli", "history label")
	if rest, ok := parseArgs(fs, args); !ok || len(rest) > 0 {
		if ok {
			fmt.Fprintf(os.Stderr, "unexpected argument %q\n", rest[0])
		}
		return 2
	}
	if !*safe && *ids == "" {
		fmt.Fprint(os.Stderr, "choose what to clean: --safe or --ids a,b,c\n")
		return 2
	}
	say := func(f string, a ...any) {
		if !*quiet && !*asJSON {
			fmt.Printf(f, a...)
		}
	}
	if _, err := checkSettings(); err != nil {
		return cliError(err)
	}
	a := newApp(false)
	items := scanItems(a)
	want := map[string]bool{}
	for _, id := range strings.Split(*ids, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	for id := range want {
		if a.defs[id] == nil { // a typo must not look like a successful cleanup
			fmt.Fprintf(os.Stderr, "unknown item %q: run 'Reclaim.exe scan' to see the ids\n", id)
			return 2
		}
	}
	var pick []cliItem
	var total int64
	needAdmin := 0
	for _, it := range items {
		if it.Size <= 0 {
			continue
		}
		if it.Never && want[it.ID] {
			say("  skip  %-40s (marked 'never clean' in the app)\n", it.Name)
			continue
		}
		if it.Admin && !a.admin && (want[it.ID] || *safe && it.Risk == "safe" && !it.Never) {
			needAdmin++
			say("  skip  %-40s (needs administrator rights)\n", it.Name)
			continue
		}
		if want[it.ID] { // asked for by name
			pick = append(pick, it)
		} else if *safe && it.Risk == "safe" && !it.Never {
			if len(it.Running) > 0 { // don't clean caches of apps that are open
				say("  skip  %-40s (%s running)\n", it.Name, strings.Join(it.Running, ", "))
				continue
			}
			pick = append(pick, it)
		} else {
			continue
		}
		total += it.Size
	}
	if len(pick) == 0 {
		say("  Nothing to clean.\n")
		if *asJSON {
			return printJSON(map[string]any{"freed": 0, "items": []any{}, "needAdmin": needAdmin})
		}
		return 0
	}
	for _, it := range pick {
		say("  %-44s %10s  [%s]\n", it.Name, fmtSize(it.Size), it.Risk)
	}
	if *asJSON && !*yes && !*quiet {
		return cliError(errString("--json needs --yes: there is no question to answer"))
	}
	if !*yes && !*quiet {
		fmt.Printf("\n  Clean %d items (%s)? [y/N] ", len(pick), fmtSize(total))
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.ToLower(strings.TrimSpace(line)) != "y" {
			fmt.Println("  Cancelled.")
			return 1
		}
	}
	var idList []string
	for _, it := range pick {
		idList = append(idList, it.ID)
	}
	t0 := time.Now()
	job, _ := a.Clean(idList, *source)
	if job == nil {
		say("  Nothing was cleaned.\n")
		return 1
	}
	<-job.done
	var freed int64
	res := []map[string]any{}
	for _, id := range job.IDs {
		f := a.items[id].Freed
		freed += f
		res = append(res, map[string]any{"id": id, "name": a.defs[id].Name, "freed": f})
	}
	if *asJSON {
		return printJSON(map[string]any{"freed": freed, "seconds": time.Since(t0).Seconds(), "items": res, "needAdmin": needAdmin})
	}
	free, _ := diskSpace(systemDrive() + `:\`)
	say("\n  Freed %s in %.1fs. %s: now has %s free.\n\n", fmtSize(freed), time.Since(t0).Seconds(), systemDrive(), fmtSize(int64(free)))
	return 0
}

func cliDrives(args []string) int {
	fs := flag.NewFlagSet("drives", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, ok := parseArgs(fs, args); !ok {
		return 2
	}
	drives := listDrives()
	if *asJSON {
		return printJSON(map[string]any{"drives": drives})
	}
	fmt.Printf("\n  %-6s %10s %10s %6s  %s\n", "DRIVE", "FREE", "SIZE", "USED", "NAME")
	for _, d := range drives {
		used := 0.0
		if d.Total > 0 {
			used = 100 * float64(d.Total-d.Free) / float64(d.Total)
		}
		fmt.Printf("  %-6s %10s %10s %5.0f%%  %s\n", d.Letter+":", fmtSize(int64(d.Free)), fmtSize(int64(d.Total)), used, d.Label)
	}
	fmt.Println()
	return 0
}

// scanFolders analyzes several folders at the same time.
func scanFolders(paths []string, then func(*FolderScan)) ([]*FolderScan, error) {
	setScanSpeed(loadSettings().Speed)
	if len(paths) == 0 {
		return nil, errString("name at least one folder")
	}
	scans := make([]*FolderScan, len(paths))
	for i, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return nil, errString("folder not found: " + p)
		}
		scans[i] = &FolderScan{Folder: abs}
	}
	var wg sync.WaitGroup
	for _, d := range scans {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.Scan(d.Folder)
			if then != nil {
				then(d)
			}
		}()
	}
	wg.Wait()
	return scans, nil
}

func cliAnalyze(args []string) int {
	fs := flag.NewFlagSet("analyze", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 20, "rows to print")
	paths, ok := parseArgs(fs, args)
	if !ok {
		return 2
	}
	scans, err := scanFolders(paths, nil)
	if err != nil {
		return cliError(err)
	}
	if *asJSON {
		var out []any
		for _, d := range scans {
			out = append(out, map[string]any{"folder": d.Folder, "size": d.Total, "files": len(d.all), "ms": d.Ms, "items": nonNil(d.Top), "types": nonNil(d.Types), "largest": nonNil(d.Files[:min(len(d.Files), max(0, *top))])})
		}
		return printJSON(map[string]any{"folders": out})
	}
	for _, d := range scans {
		fmt.Printf("\n  %s\n  %s in %d files, read in %.1fs\n\n", d.Folder, fmtSize(int64(d.Total)), len(d.all), float64(d.Ms)/1000)
		for i, x := range d.Top {
			if i >= *top {
				fmt.Printf("  %10s  and %d more\n", "", len(d.Top)-i)
				break
			}
			name := x.Name
			if x.Dir {
				name += `\`
			}
			fmt.Printf("  %10s  %s\n", fmtSize(int64(x.Size)), name)
		}
	}
	fmt.Println()
	return 0
}

func cliDups(args []string) int {
	fs := flag.NewFlagSet("dups", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 20, "sets to print")
	minSize := fs.String("min", "1MB", "smallest file to compare")
	paths, ok := parseArgs(fs, args)
	if !ok {
		return 2
	}
	least, err := parseSize(*minSize)
	if err != nil {
		return cliError(err)
	}
	scans, err := scanFolders(paths, func(d *FolderScan) { d.FindDups(max(1, least)) })
	if err != nil {
		return cliError(err)
	}
	var out []any
	for _, d := range scans {
		var wasted float64
		for _, g := range d.DupGroups {
			wasted += g.Wasted
		}
		out = append(out, map[string]any{"folder": d.Folder, "wasted": wasted, "sets": nonNil(d.DupGroups), "hardLinksIgnored": d.DupLinks})
		if *asJSON {
			continue
		}
		fmt.Printf("\n  %s\n  %d sets of identical files, %s could be freed\n", d.Folder, len(d.DupGroups), fmtSize(int64(wasted)))
		for i, g := range d.DupGroups {
			if i >= *top {
				fmt.Printf("\n  and %d more sets (use --top or --json)\n", len(d.DupGroups)-i)
				break
			}
			fmt.Printf("\n  %s each:\n", fmtSize(int64(g.Size)))
			for _, f := range g.Files {
				fmt.Printf("    %s  %s\n", f.Modified[:10], f.Rel)
			}
		}
	}
	if *asJSON {
		return printJSON(map[string]any{"folders": out})
	}
	fmt.Println()
	return 0
}

func cliSearch(args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 20, "rows to print")
	in := fs.String("in", os.Getenv("USERPROFILE"), "folder to search")
	minSize := fs.String("min", "0", "smallest size")
	older := fs.Int("older", 0, "not changed for this many days")
	kind := fs.String("kind", "files", "files, folders, any or empty")
	words, ok := parseArgs(fs, args)
	if !ok {
		return 2
	}
	least, err := parseSize(*minSize)
	if err != nil {
		return cliError(err)
	}
	if !slices.Contains([]string{"files", "folders", "any", "empty"}, *kind) {
		return cliError(errString("--kind must be files, folders, any or empty"))
	}
	root, err := filepath.Abs(*in)
	if err != nil {
		return cliError(err)
	}
	setScanSpeed(loadSettings().Speed)
	r := SearchReq{Root: root, Query: strings.Join(words, " "), Kind: *kind, MinSize: least, OlderDays: *older}
	if strings.ContainsAny(r.Query, "*?") {
		r.Mode = "glob"
	}
	s := &Search{}
	if err := s.Start(r); err != nil {
		return cliError(err)
	}
	<-s.finished
	if *asJSON {
		return printJSON(map[string]any{"root": root, "count": s.count, "size": s.bytes, "results": nonNil(s.hits)})
	}
	fmt.Println()
	for i, h := range s.hits {
		if i >= *top {
			fmt.Printf("  %10s  and %d more (use --top or --json)\n", "", s.count-int64(i))
			break
		}
		fmt.Printf("  %10s  %s  %s\n", fmtSize(int64(h.Size)), h.Modified[:min(10, len(h.Modified))], h.Path)
	}
	fmt.Printf("\n  %d found, %s, in %.1fs\n\n", s.count, fmtSize(int64(s.bytes)), float64(s.Ms)/1000)
	return 0
}

func cliHistory(args []string) int {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 20, "rows to print")
	if _, ok := parseArgs(fs, args); !ok {
		return 2
	}
	h := loadHistory()
	if *asJSON {
		return printJSON(map[string]any{"items": h})
	}
	fmt.Println()
	for i, e := range h {
		if i >= *top {
			break
		}
		what := e.Action
		if what == "" {
			what = "clean"
		}
		n, unit := len(e.Items)+e.More, "items"
		if n == 1 {
			unit = "item"
		}
		fmt.Printf("  %s  %-8s %-9s %10s  %d %s\n", strings.Replace(e.Date[:min(16, len(e.Date))], "T", " ", 1), what, e.Source, fmtSize(int64(e.Freed)), n, unit)
	}
	fmt.Printf("\n  %d entries\n\n", len(h))
	return 0
}

func cliAudit(args []string) int {
	fs := flag.NewFlagSet("audit", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	top := fs.Int("top", 20, "rows to print (0 = all)")
	words, ok := parseArgs(fs, args)
	if !ok {
		return 2
	}
	list := readAudit(*top, strings.Join(words, " "))
	if *asJSON {
		return printJSON(map[string]any{"items": list})
	}
	fmt.Println()
	for _, e := range list {
		state := "ok"
		if !e.OK {
			state = "FAILED: " + e.Error
		}
		fmt.Printf("  %s  %-9s %-9s %10s  %s  %s\n", strings.Replace(e.Time[:min(16, len(e.Time))], "T", " ", 1), e.Action, e.Source, fmtSize(e.Size), e.Target, state)
	}
	fmt.Println()
	return 0
}
