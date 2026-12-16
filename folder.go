package main

// Folder analyzer: lists any number of folders by size, groups files by type and finds
// duplicate files. Plus the shared, guarded delete used by every tab.

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type DlFile struct {
	Path     string  `json:"path"`
	Rel      string  `json:"rel"`
	Name     string  `json:"name"`
	Size     float64 `json:"size"`
	Online   float64 `json:"online,omitempty"` // size of a file that is only in the cloud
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
	Online   float64 `json:"online,omitempty"`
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
	Path    string `json:"path"`
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Partial bool   `json:"partial,omitempty"` // some of it is gone, the rest is still there
	Freed   int64  `json:"freed,omitempty"`   // bytes really deleted (permanent deletes only)
}

// FolderScan holds the analysis of one folder.
type FolderScan struct {
	ID        int
	mu        sync.Mutex
	Folder    string
	Status    string // idle | scanning | done | cancelled
	Version   int
	Done      atomic.Int64
	Bytes     atomic.Int64
	started   time.Time
	stop      *atomic.Bool
	all       []*DlFile
	Top       []DlTop
	Files     []*DlFile
	Types     []DlType
	Total     float64
	ScannedAt string
	Ms        int64

	DupStatus  string // idle | hashing | done | cancelled
	DupGroups  []DupGroup
	DupMin     int64 // smallest file compared
	DupLinks   int   // hard links left out: they share one copy on disk
	DupMs      int64
	dupStop    *atomic.Bool
	dupStarted time.Time
	dupDone    atomic.Int64 // bytes read so far
	dupTotal   atomic.Int64 // bytes to read in this step
	dupFiles   atomic.Int64 // files being compared
}

const listedFiles = 3000 // largest files sent to the page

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

func cleanRoot(root string) string {
	root = strings.TrimRight(filepath.Clean(root), `\`)
	if len(root) == 2 { // "D:" -> "D:\"
		root += `\`
	}
	return root
}

// Scan analyzes root. A running scan is left alone (Cancel ends it).
func (d *FolderScan) Scan(root string) {
	if stop := d.begin(root); stop != nil {
		d.scan(stop)
	}
}

// begin claims the scan, so callers can start it in the background and the
// page already sees it running. It returns nil if a scan is running.
func (d *FolderScan) begin(root string) *atomic.Bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Status == "scanning" {
		return nil
	}
	if d.dupStop != nil { // results of the previous folder are no longer wanted
		d.dupStop.Store(true)
	}
	d.Status, d.Folder, d.started, d.stop = "scanning", cleanRoot(root), time.Now(), new(atomic.Bool)
	d.DupStatus, d.DupGroups, d.DupLinks, d.dupStop = "idle", nil, 0, nil
	d.Done.Store(0)
	d.Bytes.Store(0)
	return d.stop
}

// Cancel stops a running scan and duplicate search. What was read so far is kept.
func (d *FolderScan) Cancel() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Status == "scanning" {
		d.stop.Store(true)
	}
	if d.DupStatus == "hashing" {
		d.dupStop.Store(true)
	}
}

func (d *FolderScan) scan(stop *atomic.Bool) {
	d.mu.Lock()
	root, start := d.Folder, d.started
	d.mu.Unlock()
	prefix := strings.TrimRight(root, `\`) + `\`
	var mu sync.Mutex
	var files []*DlFile
	walkWith(root, walkOpts{par: 32, stop: stop}, func(dir string, ents []Entry) bool {
		var local []*DlFile
		var bytes int64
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
			bytes += e.Size
			local = append(local, &DlFile{Path: p, Rel: rel, Name: e.Name(), Size: float64(e.Size), Online: float64(e.Online), mod: e.Mod, Cat: fileCat(e.Name()), top: top})
		}
		d.Done.Add(int64(len(local)))
		d.Bytes.Add(bytes)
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
			a.t.Online += f.Online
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
	listed := listing(files)
	tl := []DlType{}
	for _, t := range types {
		tl = append(tl, *t)
	}
	sort.Slice(tl, func(i, j int) bool { return tl[i].Size > tl[j].Size })

	d.mu.Lock()
	d.all, d.Top, d.Files, d.Types, d.Total = files, topList, listed, tl, total
	d.ScannedAt = time.Now().Format(time.RFC3339)
	d.Ms = time.Since(start).Milliseconds()
	d.Version++
	d.Status = "done"
	if stop.Load() {
		d.Status = "cancelled"
	}
	d.mu.Unlock()
}

// listing returns the largest files for the page. Dates are only formatted for
// these: a big folder has hundreds of thousands of files.
func listing(files []*DlFile) []*DlFile {
	out := files[:min(len(files), listedFiles)]
	for _, f := range out {
		if f.Modified == "" {
			f.Modified = f.mod.Format(time.RFC3339)
		}
	}
	return out
}

// Remove takes deleted files and folders out of the results, so a page reload
// doesn't bring them back. paths is the set of deleted paths, in lower case.
func (d *FolderScan) Remove(paths map[string]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Status == "scanning" || len(d.all) == 0 {
		return
	}
	touches := false
	for p := range paths {
		if under(p, d.Folder) || under(d.Folder, p) {
			touches = true
			break
		}
	}
	if !touches {
		return
	}
	root := strings.ToLower(d.Folder)
	gone := func(p string) bool { // p itself or any folder above it was deleted
		for p = strings.ToLower(p); ; {
			if paths[p] {
				return true
			}
			up := filepath.Dir(p)
			if up == p || len(up) < len(root) {
				return false
			}
			p = up
		}
	}
	tops, types := map[string]int{}, map[string]int{}
	for i, t := range d.Top {
		tops[t.Name] = i
	}
	for i, t := range d.Types {
		types[t.Cat] = i
	}
	top, kinds := slices.Clone(d.Top), slices.Clone(d.Types) // the old slices may be in use by a response
	var keep []*DlFile
	for _, f := range d.all {
		if !gone(f.Path) {
			keep = append(keep, f)
			continue
		}
		d.Total -= f.Size
		if i, ok := tops[f.top]; ok {
			top[i].Size -= f.Size
			top[i].Online -= f.Online
			top[i].Files--
		}
		if i, ok := types[f.Cat]; ok {
			kinds[i].Size -= f.Size
			kinds[i].Count--
		}
	}
	d.all, d.Files = keep, listing(keep)
	d.Top = slices.DeleteFunc(top, func(t DlTop) bool { return gone(t.Path) })
	d.Types = slices.DeleteFunc(kinds, func(t DlType) bool { return t.Count <= 0 })
	var groups []DupGroup
	for _, g := range d.DupGroups {
		var left []DupFile
		for _, f := range g.Files {
			if !gone(f.Path) {
				left = append(left, f)
			}
		}
		if len(left) > 1 {
			groups = append(groups, DupGroup{Size: g.Size, Wasted: g.Size * float64(len(left)-1), Files: left})
		}
	}
	d.DupGroups = groups
}

const (
	dupMinDefault = 1 << 20   // files smaller than this are not compared by default
	dupSample     = 128 << 10 // bytes hashed at each end before a full comparison
)

// hashFile hashes a whole file, or only its two ends when sample is set (the
// ends differ in almost every pair of different files of the same size).
// It returns "" if the file can't be read or stop was set.
func hashFile(p string, sample bool, stop *atomic.Bool, progress *atomic.Int64) string {
	f, err := os.Open(longPath(p))
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 1<<20)
	read := func(r io.Reader) bool {
		for stop == nil || !stop.Load() {
			n, err := r.Read(buf)
			h.Write(buf[:n])
			if progress != nil {
				progress.Add(int64(n))
			}
			if err == io.EOF {
				return true
			}
			if err != nil {
				return false
			}
		}
		return false
	}
	if sample {
		if !read(io.LimitReader(f, dupSample)) {
			return ""
		}
		if _, err := f.Seek(-dupSample, io.SeekEnd); err != nil {
			return ""
		}
		if !read(io.LimitReader(f, dupSample)) {
			return ""
		}
	} else if !read(f) {
		return ""
	}
	return string(h.Sum(nil))
}

// fileID identifies the file on disk. Hard links are several names for one
// file: they have the same id and use the space only once.
func fileID(p string) (id [3]uint32, ok bool) {
	u, err := syscall.UTF16PtrFromString(longPath(p))
	if err != nil {
		return id, false
	}
	h, err := syscall.CreateFile(u, 0, 7, nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return id, false
	}
	defer syscall.CloseHandle(h)
	var fi syscall.ByHandleFileInformation
	if syscall.GetFileInformationByHandle(h, &fi) != nil {
		return id, false
	}
	return [3]uint32{fi.VolumeSerialNumber, fi.FileIndexHigh, fi.FileIndexLow}, true
}

// regroup splits every group by key(file), which runs for all files of all
// groups in one shared pool. Files with key "" and groups of one are dropped.
func regroup(groups [][]*DlFile, key func(f *DlFile) string) [][]*DlFile {
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	keys := make([][]string, len(groups))
	for i, g := range groups {
		keys[i] = make([]string, len(g))
		for k, f := range g {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				keys[i][k] = key(f)
			}()
		}
	}
	wg.Wait()
	var out [][]*DlFile
	for i, g := range groups {
		by := map[string][]*DlFile{}
		for k, f := range g {
			if keys[i][k] != "" {
				by[keys[i][k]] = append(by[keys[i][k]], f)
			}
		}
		for _, x := range by {
			if len(x) > 1 {
				out = append(out, x)
			}
		}
	}
	return out
}

// FindDups compares files of at least minSize bytes (0 = 1 MB): same size,
// then both ends, then the whole content, so only true copies are reported.
func (d *FolderScan) FindDups(minSize int64) {
	if run := d.beginDups(minSize); run != nil {
		run()
	}
}

// beginDups marks the comparison as running and returns the function that does
// the work, or nil if the folder isn't ready or is being compared already. The
// page asks for the status right after starting, so it has to be set by then.
func (d *FolderScan) beginDups(minSize int64) func() {
	if minSize <= 0 {
		minSize = dupMinDefault
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.Status != "done" && d.Status != "cancelled" || d.DupStatus == "hashing" {
		return nil
	}
	stop := new(atomic.Bool)
	d.DupStatus, d.DupGroups, d.DupLinks, d.DupMin, d.dupStop, d.dupStarted = "hashing", nil, 0, minSize, stop, time.Now()
	d.dupDone.Store(0)
	d.dupTotal.Store(0)
	d.dupFiles.Store(0)
	all := d.all
	return func() { d.compare(all, minSize, stop) }
}

func (d *FolderScan) compare(all []*DlFile, minSize int64, stop *atomic.Bool) {
	bySize := map[int64][]*DlFile{}
	for _, f := range all {
		if n := int64(f.Size); n >= minSize {
			bySize[n] = append(bySize[n], f)
		}
	}
	var cands [][]*DlFile
	var links atomic.Int64
	for _, g := range bySize {
		if len(g) > 1 {
			cands = append(cands, g)
		}
	}
	// names of the same file on disk count once
	{
		var wg sync.WaitGroup
		sem := make(chan struct{}, 16)
		for i := range cands {
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				seen := map[[3]uint32]bool{}
				var keep []*DlFile
				for _, f := range cands[i] {
					id, ok := fileID(f.Path)
					if ok && seen[id] {
						links.Add(1)
						continue
					}
					if ok {
						seen[id] = true
					}
					keep = append(keep, f)
				}
				cands[i] = keep
			}()
		}
		wg.Wait()
	}
	// step sets the totals the page shows for the next round of reading.
	step := func(gs [][]*DlFile, perFile func(size int64) int64) {
		var bytes, files int64
		for _, g := range gs {
			files += int64(len(g))
			bytes += perFile(int64(g[0].Size)) * int64(len(g))
		}
		d.dupDone.Store(0)
		d.dupTotal.Store(bytes)
		d.dupFiles.Store(files)
	}
	cands = slices.DeleteFunc(cands, func(g []*DlFile) bool { return len(g) < 2 })
	step(cands, func(n int64) int64 { return min(n, 2*dupSample) })
	same := regroup(cands, func(f *DlFile) string { return hashFile(f.Path, f.Size > 2*dupSample, stop, &d.dupDone) })
	var done, full [][]*DlFile
	for _, g := range same {
		if g[0].Size > 2*dupSample {
			full = append(full, g)
		} else {
			done = append(done, g) // small enough to have been read completely
		}
	}
	step(full, func(n int64) int64 { return n })
	done = append(done, regroup(full, func(f *DlFile) string { return hashFile(f.Path, false, stop, &d.dupDone) })...)

	d.mu.Lock()
	defer d.mu.Unlock()
	if d.dupStop != stop { // another folder was scanned meanwhile: these results are not for it
		return
	}
	// Files deleted during the comparison are not copies any more. Listing one
	// as the copy to keep would let the user delete the last real one.
	here := make(map[*DlFile]bool, len(d.all))
	for _, f := range d.all {
		here[f] = true
	}
	groups := []DupGroup{}
	for _, g := range done {
		g = slices.DeleteFunc(g, func(f *DlFile) bool { return !here[f] })
		if len(g) < 2 {
			continue
		}
		sort.Slice(g, func(i, j int) bool {
			if !g[i].mod.Equal(g[j].mod) {
				return g[i].mod.After(g[j].mod)
			}
			return g[i].Path < g[j].Path
		})
		dg := DupGroup{Size: g[0].Size, Wasted: g[0].Size * float64(len(g)-1)}
		for _, f := range g {
			dg.Files = append(dg.Files, DupFile{Path: f.Path, Rel: f.Rel, Name: f.Name, Modified: f.mod.Format(time.RFC3339)})
		}
		groups = append(groups, dg)
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Wasted > groups[j].Wasted })
	d.DupGroups, d.DupLinks, d.DupStatus, d.DupMs = groups, int(links.Load()), "done", time.Since(d.dupStarted).Milliseconds()
	if stop.Load() {
		d.DupStatus = "cancelled"
	}
}

func (d *FolderScan) JSON(full, dups bool) map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	dup := map[string]any{"status": d.DupStatus, "done": d.dupDone.Load(), "total": d.dupTotal.Load(), "files": d.dupFiles.Load(), "min": d.DupMin, "links": d.DupLinks, "ms": d.DupMs}
	var wasted float64
	for _, g := range d.DupGroups {
		wasted += g.Wasted
	}
	dup["sets"], dup["wasted"] = len(d.DupGroups), wasted
	ready := d.Status == "done" || d.Status == "cancelled"
	if dups && (d.DupStatus == "done" || d.DupStatus == "cancelled") {
		dup["groups"] = nonNil(d.DupGroups)
	}
	o := map[string]any{"id": d.ID, "folder": d.Folder, "status": d.Status, "version": d.Version, "done": d.Done.Load(), "bytes": d.Bytes.Load(), "ms": d.Ms, "dup": dup}
	if d.Status == "scanning" {
		o["elapsed"] = time.Since(d.started).Milliseconds()
	}
	if ready {
		o["total"], o["count"] = d.Total, len(d.all)
	}
	if full && ready {
		o["scannedAt"], o["listed"] = d.ScannedAt, len(d.Files)
		o["top"], o["files"], o["types"] = nonNil(d.Top), nonNil(d.Files), nonNil(d.Types)
	}
	return o
}

// Folders runs any number of folder analyses side by side.
type Folders struct {
	mu   sync.Mutex
	list []*FolderScan // oldest first
	seq  int
}

const keepFolders = 8 // finished analyses kept open

// Start analyzes path in the background. A folder that is already open is
// scanned again in place.
func (f *Folders) Start(path string) (*FolderScan, error) { return f.StartThen(path, nil) }

// StartThen is Start, and calls then when the scan has finished normally.
func (f *Folders) StartThen(path string, then func(*FolderScan)) (*FolderScan, error) {
	if !filepath.IsAbs(path) {
		return nil, errString("choose a full folder path")
	}
	path = cleanRoot(path)
	if fi, err := os.Stat(path); err != nil || !fi.IsDir() {
		return nil, errString("folder not found")
	}
	f.mu.Lock()
	var d *FolderScan
	for _, x := range f.list {
		x.mu.Lock()
		if strings.EqualFold(x.Folder, path) {
			d = x
		}
		x.mu.Unlock()
	}
	var stop *atomic.Bool
	if d == nil {
		f.seq++
		d = &FolderScan{ID: f.seq, Status: "idle", DupStatus: "idle"}
		stop = d.begin(path) // claimed before anyone can see it
		f.list = append(f.list, d)
		f.trim()
	} else {
		stop = d.begin(path)
	}
	f.mu.Unlock()
	if stop != nil {
		go func() {
			d.scan(stop)
			if then != nil && !stop.Load() {
				then(d)
			}
		}()
	}
	return d, nil
}

// trim closes the oldest finished analyses when too many are open.
func (f *Folders) trim() {
	for i := 0; len(f.list) > keepFolders && i < len(f.list)-1; {
		d := f.list[i]
		d.mu.Lock()
		busy := d.Status == "scanning" || d.DupStatus == "hashing"
		d.mu.Unlock()
		if busy {
			i++
			continue
		}
		f.list = slices.Delete(f.list, i, i+1)
	}
}

// Get returns an open analysis; id 0 means the newest one. nil if there is none.
func (f *Folders) Get(id int) *FolderScan {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.list) - 1; i >= 0; i-- {
		if id == 0 || f.list[i].ID == id {
			return f.list[i]
		}
	}
	return nil
}

func (f *Folders) All() []*FolderScan {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list)
}

// Close stops an analysis and forgets its results.
func (f *Folders) Close(id int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = slices.DeleteFunc(f.list, func(d *FolderScan) bool {
		if d.ID != id {
			return false
		}
		d.Cancel()
		return true
	})
}

// deleter deletes user-chosen paths for good, or recycles them. stop (may be
// nil) ends a permanent delete early; the Recycle Bin can't be interrupted.
type deleter struct {
	permanent bool
	stop      *atomic.Bool
}

// paths deletes what passes the guard and, when `within` is set, is also
// inside that folder.
func (x deleter) paths(paths []string, within string) []DelResult {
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
	var fails map[string]string
	did := make([]swept, len(okPaths))
	if x.permanent {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for k, p := range okPaths {
			wg.Add(1)
			go func() {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				if x.stop == nil || !x.stop.Load() {
					sweeper{stop: x.stop, did: &did[k]}.tree(p)
				}
			}()
		}
		wg.Wait()
	} else {
		fails = recycleAll(okPaths)
	}
	for k, i := range okIdx {
		res[i].OK = !exists(okPaths[k]) // a partly failed batch still moved some items
		res[i].Freed = did[k].bytes.Load()
		if !res[i].OK {
			why := fails[okPaths[k]]
			switch {
			case x.stop != nil && x.stop.Load():
				why = "Stopped before it was finished"
			case why == "":
				why = "Some files are in use or need administrator rights"
			}
			if n := did[k].files.Load(); n > 0 {
				res[i].Partial = true
				unit := "files"
				if n == 1 {
					unit = "file"
				}
				why = fmt.Sprintf("Only partly deleted (%d %s, %s). The rest is still there: %s", n, unit, fmtSize(res[i].Freed), strings.ToLower(why[:1])+why[1:])
			}
			res[i].Error = why
		}
	}
	return res
}

// withinAny deletes paths that are each inside one of roots: the Space map can
// show several drives and folders at once. Every path still gets the full
// checks against the root it belongs to.
func (x deleter) withinAny(paths []string, roots []string) []DelResult {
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
		for j, r := range x.paths(ps, root) {
			res[idx[j]] = r
		}
	}
	return res
}

// DeleteReq is a delete asked for by the page.
type DeleteReq struct {
	Paths     []string  `json:"paths"`
	Sizes     []float64 `json:"sizes"` // for the history only
	Permanent bool      `json:"permanent"`
	Within    string    `json:"within"`
	WithinAny []string  `json:"withinAny"` // the Space map: inside any mapped location
	Empty     []string  `json:"empty"`     // paths picked as empty folders: refused if something is in them now
	Source    string    `json:"source"`    // folders | search | map
	// Copies lists, for files picked as duplicates, the identical files that
	// are meant to stay. A file is refused when none of them is there any more.
	Copies map[string][]string `json:"copies"`
}

// hasCopy reports whether one of the copies of p that should stay still exists
// with the same size, and is not being deleted together with p.
func hasCopy(p string, copies []string, deleting map[string]bool) bool {
	a, err := os.Lstat(longPath(p))
	if err != nil {
		return true // p itself is gone: deleting it reports that
	}
	for _, c := range copies {
		b, err := os.Lstat(longPath(c))
		if err != nil || !b.Mode().IsRegular() || b.Size() != a.Size() || os.SameFile(a, b) {
			continue
		}
		going := false
		for q := strings.ToLower(filepath.Clean(c)); !going; {
			going = deleting[q]
			up := filepath.Dir(q)
			if up == q {
				break
			}
			q = up
		}
		if !going {
			return true
		}
	}
	return false
}

func (r DeleteReq) run(stop *atomic.Bool) []DelResult {
	res := make([]DelResult, len(r.Paths))
	empty := map[string]bool{}
	for _, p := range r.Empty {
		empty[strings.ToLower(p)] = true
	}
	deleting := map[string]bool{}
	for _, p := range r.Paths {
		deleting[strings.ToLower(filepath.Clean(p))] = true
	}
	var paths []string
	var idx []int
	for i, p := range r.Paths {
		if empty[strings.ToLower(p)] && hasContent(p) {
			res[i] = DelResult{Path: p, Error: "This folder is no longer empty"}
			continue
		}
		if c := r.Copies[p]; len(c) > 0 && !hasCopy(p, c, deleting) {
			res[i] = DelResult{Path: p, Error: "The copy that should stay is gone or has changed, so this may be the last one. Compare the folder again"}
			continue
		}
		paths = append(paths, p)
		idx = append(idx, i)
	}
	var part []DelResult
	x := deleter{r.Permanent, stop}
	if len(r.WithinAny) > 0 {
		part = x.withinAny(paths, r.WithinAny)
	} else {
		part = x.paths(paths, r.Within)
	}
	for k, i := range idx {
		res[i] = part[k]
	}
	return res
}

// DeleteInfo is what the page should say before a delete: how much is in the
// chosen items now, and what is different about files in OneDrive.
type DeleteInfo struct {
	Files       int64 `json:"files"`
	Bytes       int64 `json:"bytes"`       // on this disk
	Online      int64 `json:"online"`      // files that are only in the cloud
	OnlineBytes int64 `json:"onlineBytes"` // and their size there
	OneDrive    bool  `json:"oneDrive"`    // something is in a OneDrive folder
	Cut         bool  `json:"cut"`         // too much to count in time: the numbers are too low
}

// inspect looks into the paths for at most the given time. It only reads.
func inspect(paths []string, limit time.Duration) DeleteInfo {
	var files, size, online, onlineBytes atomic.Int64
	var stop atomic.Bool
	timer := time.AfterFunc(limit, func() { stop.Store(true) })
	defer timer.Stop()
	var drives []string
	for _, k := range []string{"OneDrive", "OneDriveConsumer", "OneDriveCommercial"} {
		if v := os.Getenv(k); v != "" {
			drives = append(drives, v)
		}
	}
	drives = withReal(drives)
	count := func(e Entry) {
		files.Add(1)
		size.Add(e.Size)
		if e.Online > 0 {
			online.Add(1)
			onlineBytes.Add(e.Online)
		}
	}
	var out DeleteInfo
	// the files chosen from one folder are found with one listing of it
	single := map[string]map[string]bool{}
	for _, p := range paths {
		if pathFormReason(p) != "" {
			continue
		}
		p = filepath.Clean(p)
		for _, d := range drives {
			out.OneDrive = out.OneDrive || under(p, d)
		}
		if isLink(p) {
			continue
		}
		if !isDir(p) {
			dir := filepath.Dir(p)
			if single[dir] == nil {
				single[dir] = map[string]bool{}
			}
			single[dir][strings.ToLower(filepath.Base(p))] = true
			continue
		}
		walkWith(p, walkOpts{par: walkPar, stop: &stop}, func(_ string, ents []Entry) bool {
			for _, e := range ents {
				if !e.dir && !e.link {
					count(e)
				}
			}
			return true
		})
	}
	for dir, names := range single {
		if stop.Load() {
			break
		}
		for _, e := range readDir(dir) {
			if !e.dir && !e.link && names[strings.ToLower(e.name)] {
				count(e)
			}
		}
	}
	out.Files, out.Bytes, out.Online, out.OnlineBytes, out.Cut = files.Load(), size.Load(), online.Load(), onlineBytes.Load(), stop.Load()
	return out
}

// filesBelow lists the files that are under dir now (lower case).
func filesBelow(dir string) map[string]bool {
	var mu sync.Mutex
	out := map[string]bool{}
	walkWith(dir, walkOpts{par: walkPar}, func(d string, ents []Entry) bool {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range ents {
			if !e.dir {
				out[strings.ToLower(filepath.Join(d, e.name))] = true
			}
		}
		return true
	})
	return out
}

// vanished returns the analyzed files under dir that are not in left.
func (d *FolderScan) vanished(dir string, left map[string]bool) map[string]bool {
	d.mu.Lock()
	all := d.all
	d.mu.Unlock()
	gone := map[string]bool{}
	for _, f := range all {
		if l := strings.ToLower(f.Path); !left[l] && inside(f.Path, dir) {
			gone[l] = true
		}
	}
	return gone
}

// hasContent reports whether anything other than empty folders is below dir,
// or whether that can't be told.
func hasContent(dir string) bool {
	var found atomic.Bool
	walkWith(dir, walkOpts{par: 4, stop: &found}, func(_ string, ents []Entry) bool {
		if ents == nil {
			found.Store(true)
		}
		for _, e := range ents {
			if !e.dir {
				found.Store(true)
			}
		}
		return true
	})
	return found.Load()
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
