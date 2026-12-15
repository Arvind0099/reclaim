package main

// Folder analyzer: lists any folder by size, groups files by type and finds
// duplicate files. Plus the shared, guarded delete used by every tab.

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type DlFile struct {
	Path     string  `json:"path"`
	Rel      string  `json:"rel"`
	Name     string  `json:"name"`
	Size     float64 `json:"size"`
	Modified string  `json:"modified"`
	Cat      string  `json:"cat"`
	mod      time.Time
	top      string
}

type DlTop struct {
	Path     string  `json:"path"`
	Name     string  `json:"name"`
	Dir      bool    `json:"dir"`
	Size     float64 `json:"size"`
	Files    int     `json:"files"`
	Modified string  `json:"modified"`
	Cat      string  `json:"cat"`
}

type DlType struct {
	Cat   string  `json:"cat"`
	Count int     `json:"count"`
	Size  float64 `json:"size"`
}

type DupFile struct {
	Path     string `json:"path"`
	Rel      string `json:"rel"`
	Name     string `json:"name"`
	Modified string `json:"modified"`
}
type DupGroup struct {
	Size   float64   `json:"size"`
	Wasted float64   `json:"wasted"`
	Files  []DupFile `json:"files"`
}

type DelResult struct {
	Path  string `json:"path"`
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

// FolderScan holds the analysis of one folder.
type FolderScan struct {
	mu        sync.Mutex
	Folder    string
	Status    string // idle | scanning | done
	Version   int
	Done      atomic.Int64
	all       []*DlFile
	Top       []DlTop
	Files     []*DlFile
	Types     []DlType
	Total     float64
	ScannedAt string
	Ms        int64

	DupStatus string
	DupDone   atomic.Int64
	DupTotal  int64
	DupGroups []DupGroup
}

var extCat = map[string]string{}

func init() {
	for cat, exts := range map[string]string{
		"Video":           "mp4 mkv avi mov webm flv m4v wmv ts 3gp",
		"Archive":         "zip rar 7z tar gz tgz xz bz2 zst",
		"Disk image":      "iso img vhd vhdx vmdk ova qcow2 wim esd",
		"App / installer": "exe msi msix msixbundle appx apk xapk apks aab dmg deb rpm jar",
		"Document":        "pdf doc docx ppt pptx xls xlsx csv epub txt md odt",
		"Image":           "jpg jpeg png gif webp heic bmp svg psd raw tif tiff",
		"Audio":           "mp3 wav flac m4a aac ogg opus wma",
		"Code":            "py js go java c cpp cs json xml html css ipynb sql sh ps1",
	} {
		for _, e := range strings.Fields(exts) {
			extCat["."+e] = cat
		}
	}
}

func fileCat(name string) string {
	if c, ok := extCat[strings.ToLower(filepath.Ext(name))]; ok {
		return c
	}
	return "Other"
}

func (d *FolderScan) Scan(root string) {
	root = strings.TrimRight(filepath.Clean(root), `\`)
	if len(root) == 2 { // "D:" -> "D:\"
		root += `\`
	}
	d.mu.Lock()
	if d.Status == "scanning" {
		d.mu.Unlock()
		return
	}
	d.Status, d.Folder = "scanning", root
	d.DupStatus, d.DupGroups = "idle", nil
	d.Done.Store(0)
	d.mu.Unlock()

	start := time.Now()
	prefix := strings.TrimRight(root, `\`) + `\`
	var mu sync.Mutex
	var files []*DlFile
	walk(root, 32, func(dir string, ents []Entry) bool {
		var local []*DlFile
		for _, e := range ents {
			if e.dir || e.link {
				continue
			}
			p := filepath.Join(dir, e.Name())
			rel := strings.TrimPrefix(p, prefix)
			top := rel
			if i := strings.IndexByte(rel, '\\'); i >= 0 {
				top = rel[:i]
			}
			local = append(local, &DlFile{Path: p, Rel: rel, Name: e.Name(), Size: float64(e.Size), mod: e.Mod, Modified: e.Mod.Format(time.RFC3339), Cat: fileCat(e.Name()), top: top})
		}
		d.Done.Add(int64(len(local)))
		mu.Lock()
		files = append(files, local...)
		mu.Unlock()
		return true
	})

	type agg struct {
		t    *DlTop
		mod  time.Time
		cats map[string]float64
	}
	tops := map[string]*agg{}
	for _, e := range readDir(root) {
		if e.link {
			continue
		}
		tops[e.Name()] = &agg{t: &DlTop{Path: filepath.Join(root, e.Name()), Name: e.Name(), Dir: e.IsDir(), Cat: fileCat(e.Name())}, mod: e.Mod, cats: map[string]float64{}}
	}
	types := map[string]*DlType{}
	var total float64
	for _, f := range files {
		total += f.Size
		ty := types[f.Cat]
		if ty == nil {
			ty = &DlType{Cat: f.Cat}
			types[f.Cat] = ty
		}
		ty.Count++
		ty.Size += f.Size
		if a := tops[f.top]; a != nil {
			a.t.Size += f.Size
			a.t.Files++
			a.cats[f.Cat] += f.Size
			if f.mod.After(a.mod) {
				a.mod = f.mod
			}
		}
	}
	topList := []DlTop{}
	for _, a := range tops {
		if a.t.Dir {
			best, bs := "Other", -1.0
			for c, s := range a.cats {
				if s > bs {
					best, bs = c, s
				}
			}
			a.t.Cat = best
		}
		a.t.Modified = a.mod.Format(time.RFC3339)
		topList = append(topList, *a.t)
	}
	sort.Slice(topList, func(i, j int) bool { return topList[i].Size > topList[j].Size })
	sort.Slice(files, func(i, j int) bool { return files[i].Size > files[j].Size })
	n := min(len(files), 3000)
	tl := []DlType{}
	for _, t := range types {
		tl = append(tl, *t)
	}
	sort.Slice(tl, func(i, j int) bool { return tl[i].Size > tl[j].Size })

	d.mu.Lock()
	d.all, d.Top, d.Files, d.Types, d.Total = files, topList, files[:n], tl, total
	d.ScannedAt = time.Now().Format(time.RFC3339)
	d.Ms = time.Since(start).Milliseconds()
	d.Version++
	d.Status = "done"
	d.mu.Unlock()
}

func md5Of(p string, limit int64) string {
	f, err := os.Open(longPath(p))
	if err != nil {
		return ""
	}
	defer f.Close()
	h := md5.New()
	var r io.Reader = f
	if limit > 0 {
		r = io.LimitReader(f, limit)
	}
	if _, err := io.Copy(h, r); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

// hashGroups splits files into groups with identical hashes (parallel).
func hashGroups(files []*DlFile, limit int64, progress *atomic.Int64) [][]*DlFile {
	hashes := make([]string, len(files))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i, f := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			hashes[i] = md5Of(f.Path, limit)
			<-sem
			if progress != nil {
				progress.Add(1)
			}
		}()
	}
	wg.Wait()
	by := map[string][]*DlFile{}
	for i, h := range hashes {
		if h != "" {
			by[h] = append(by[h], files[i])
		}
	}
	var out [][]*DlFile
	for _, g := range by {
		if len(g) > 1 {
			out = append(out, g)
		}
	}
	return out
}

// FindDups compares files of 1 MB or more: same size, then the first 4 MB,
// then a full hash, so only true copies are reported.
func (d *FolderScan) FindDups() {
	d.mu.Lock()
	if d.Status != "done" || d.DupStatus == "hashing" {
		d.mu.Unlock()
		return
	}
	d.DupStatus = "hashing"
	all := d.all
	d.mu.Unlock()

	bySize := map[float64][]*DlFile{}
	for _, f := range all {
		if f.Size >= 1<<20 {
			bySize[f.Size] = append(bySize[f.Size], f)
		}
	}
	var cands [][]*DlFile
	var total int64
	for _, g := range bySize {
		if len(g) > 1 {
			cands = append(cands, g)
			total += int64(len(g))
		}
	}
	d.DupDone.Store(0)
	d.DupTotal = total

	groups := []DupGroup{}
	for _, g := range cands {
		for _, q := range hashGroups(g, 4<<20, &d.DupDone) {
			for _, full := range hashGroups(q, 0, nil) {
				sort.Slice(full, func(i, j int) bool { return full[i].mod.After(full[j].mod) })
				dg := DupGroup{Size: full[0].Size, Wasted: full[0].Size * float64(len(full)-1)}
				for _, f := range full {
					dg.Files = append(dg.Files, DupFile{Path: f.Path, Rel: f.Rel, Name: f.Name, Modified: f.Modified})
				}
				groups = append(groups, dg)
			}
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Wasted > groups[j].Wasted })
	d.mu.Lock()
	d.DupGroups, d.DupStatus = groups, "done"
	d.mu.Unlock()
}

func (d *FolderScan) JSON(full, dups bool) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	dup := map[string]any{"status": d.DupStatus, "done": d.DupDone.Load(), "total": d.DupTotal}
	if dups && d.DupStatus == "done" {
		dup["groups"] = nonNil(d.DupGroups)
	}
	o := map[string]any{"folder": d.Folder, "status": d.Status, "version": d.Version, "done": d.Done.Load(), "ms": d.Ms, "dup": dup}
	if full && d.Status == "done" {
		o["total"], o["count"], o["scannedAt"] = d.Total, len(d.all), d.ScannedAt
		o["top"], o["files"], o["types"] = nonNil(d.Top), nonNil(d.Files), nonNil(d.Types)
	}
	return o
}

// deletePaths deletes (or recycles) user-chosen paths. Each one must pass the
// guard, and when `within` is set it must also be inside that folder.
func deletePaths(paths []string, permanent bool, within string) []DelResult {
	res := make([]DelResult, len(paths))
	var okPaths []string
	var okIdx []int
	realWithin := ""
	if within != "" {
		within = filepath.Clean(within)
		realWithin, _ = realPath(within)
	}
	for i, p := range paths {
		res[i].Path = p
		reason := protectedReason(p)
		p = filepath.Clean(p)
		switch {
		case reason != "":
			res[i].Error = reason
		case within != "" && !inside(p, within):
			res[i].Error = "Outside the folder being cleaned"
		case within != "" && !insideReal(p, realWithin):
			res[i].Error = "Reaches outside the folder being cleaned through a link"
		case !exists(p):
			res[i].Error = "Not found"
		default:
			okPaths = append(okPaths, p)
			okIdx = append(okIdx, i)
		}
	}
	failMsg := "Some files are in use"
	if permanent {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for _, p := range okPaths {
			wg.Add(1)
			go func() { defer wg.Done(); sem <- struct{}{}; removeTree(p); <-sem }()
		}
		wg.Wait()
	} else if err := recycle(okPaths...); err != nil {
		failMsg = err.Error()
	}
	for k, i := range okIdx {
		res[i].OK = !exists(okPaths[k]) // a partly failed batch still moved some items
		if !res[i].OK {
			res[i].Error = failMsg
		}
	}
	return res
}

// deleteWithinAny deletes paths that are each inside one of roots: the Space
// map can show several drives and folders at once. Every path still gets the
// full deletePaths checks against the root it belongs to.
func deleteWithinAny(paths []string, permanent bool, roots []string) []DelResult {
	res := make([]DelResult, len(paths))
	groups := map[string][]int{}
	var order []string
	for i, p := range paths {
		res[i].Path = p
		root := ""
		for _, r := range roots {
			if r != "" && inside(filepath.Clean(p), r) {
				root = r
				break
			}
		}
		if root == "" {
			res[i].Error = "Outside the mapped folders"
			continue
		}
		if _, ok := groups[root]; !ok {
			order = append(order, root)
		}
		groups[root] = append(groups[root], i)
	}
	for _, root := range order {
		idx := groups[root]
		ps := make([]string, len(idx))
		for j, i := range idx {
			ps[j] = paths[i]
		}
		for j, x := range deletePaths(ps, permanent, root) {
			res[idx[j]] = x
		}
	}
	return res
}

// insideReal reports whether p, resolved by Windows, is inside realRoot. The
// last part of p is not followed: deleting a link removes only the link.
func insideReal(p, realRoot string) bool {
	if realRoot == "" {
		return false
	}
	parent, ok := realPath(filepath.Dir(p))
	return ok && (strings.EqualFold(parent, realRoot) || inside(parent, realRoot))
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
