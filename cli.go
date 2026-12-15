package main

// Command-line interface, used for scripting and the weekly scheduled task.

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

const cliHelp = `Reclaim - fast, safe disk cleanup for Windows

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
`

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
	Running []string `json:"running,omitempty"`
}

func scanItems(a *App) []cliItem {
	t0 := time.Now()
	a.Scan()
	_ = t0
	procs := runningProcs()
	var out []cliItem
	for _, t := range a.order {
		it := cliItem{ID: t.ID, Cat: t.Cat, Name: t.Name, Risk: t.Risk, Size: a.items[t.ID].Size, Admin: t.Admin}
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
	if fs.Parse(args) != nil {
		return 2
	}
	a := newApp(false)
	t0 := time.Now()
	items := scanItems(a)
	if *asJSON {
		json.NewEncoder(os.Stdout).Encode(map[string]any{"items": items, "ms": time.Since(t0).Milliseconds()})
		return 0
	}
	var total, safe int64
	fmt.Printf("\n  %-26s %-9s %10s  %s\n", "ID", "RISK", "SIZE", "NAME")
	for _, it := range items {
		if it.Size <= 0 {
			continue
		}
		total += it.Size
		if it.Risk == "safe" {
			safe += it.Size
		}
		note := ""
		if it.Admin && !a.admin {
			note = "  (needs admin)"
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
	if fs.Parse(args) != nil {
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
	a := newApp(false)
	items := scanItems(a)
	want := map[string]bool{}
	for _, id := range strings.Split(*ids, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	var pick []cliItem
	var total int64
	for _, it := range items {
		if it.Size <= 0 {
			continue
		}
		if *safe && it.Risk == "safe" && !(it.Admin && !a.admin) {
			if len(it.Running) > 0 { // don't clean caches of apps that are open
				say("  skip  %-40s (%s running)\n", it.Name, strings.Join(it.Running, ", "))
				continue
			}
			pick = append(pick, it)
		} else if want[it.ID] {
			pick = append(pick, it)
		} else {
			continue
		}
		total += it.Size
	}
	if len(pick) == 0 {
		say("  Nothing to clean.\n")
		if *asJSON {
			json.NewEncoder(os.Stdout).Encode(map[string]any{"freed": 0, "items": []any{}})
		}
		return 0
	}
	for _, it := range pick {
		say("  %-44s %10s  [%s]\n", it.Name, fmtSize(it.Size), it.Risk)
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
		json.NewEncoder(os.Stdout).Encode(map[string]any{"freed": freed, "seconds": time.Since(t0).Seconds(), "items": res})
		return 0
	}
	free, _ := diskSpace(systemDrive() + `:\`)
	say("\n  Freed %s in %.1fs. %s: now has %s free.\n\n", fmtSize(freed), time.Since(t0).Seconds(), systemDrive(), fmtSize(int64(free)))
	return 0
}
