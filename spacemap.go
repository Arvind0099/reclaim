package main

// Space map: walks one or more drives or folders in parallel and keeps a tree
// of folder sizes, how much was written in the last 7 days (what is growing),
// the file types in every folder and the big files. Several roots (for
// example C:, E: and OneDrive) are shown under one "This PC" node.

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	recentWindow = 7 * 24 * time.Hour // how far back "written recently" looks
	bigFile      = 20 << 20           // files this big are listed by name
	nMapCats     = 9
)

// mapCats are the file types of fileCat, in a fixed order.
var mapCats = [nMapCats]string{"Video", "Archive", "Disk image", "App / installer", "Document", "Image", "Audio", "Code", "Other"}

var mapCatIndex = func() map[string]uint8 {
	m := map[string]uint8{}
	for i, c := range mapCats {
		m[c] = uint8(i)
	}
	return m
}()

func catOf(name string) uint8 {
	if i, ok := mapCatIndex[fileCat(name)]; ok {
		return i
	}
	return nMapCats - 1
}

type mapFile struct {
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	Size      float64 `json:"size"`
	Modified  string  `json:"modified"`
	Cat       string  `json:"cat"`
	Protected string  `json:"protected,omitempty"` // filled in when sent, not stored
	Dir       bool    `json:"dir,omitempty"`       // only in insight lists
	Note      string  `json:"note,omitempty"`      // what this kind of file usually is
	Total     int64   `json:"total,omitempty"`     // growing folders: their whole size (Size is what was written)
	recent    bool
	mod       time.Time
}

// catSize is the bytes and number of files of one type directly in a folder.
// Only the types present are stored, which keeps big maps small.
type catSize struct {
	size int64
	n    int32
	cat  uint8
}

type mapNode struct {
	Name     string
	Path     string // "" for the "This PC" node above several roots
	Children []*mapNode
	Big      []mapFile // files >= bigFile directly in this folder
	types    []catSize // files directly in this folder, by type
	own      int64     // bytes of files directly here
	ownNew   int64
	ownFiles int64
	Total    int64
	Recent   int64
	Files    int64
	Denied   bool // could not be read
	links    bool // holds links, which are not followed or counted
}

type SpaceMap struct {
	mu      sync.Mutex
	Root    *mapNode
	index   map[string]*mapNode
	Roots   []string
	Status  string // idle | scanning | done
	Partial bool   // the last scan was stopped early
	Version int
	Denied  int // folders that could not be read
	stop    *atomic.Bool
	insight []Insight // computed from the tree on first use
	Dirs    atomic.Int64
	FilesN  atomic.Int64
	Bytes   atomic.Int64
	Started time.Time
	Ms      int64
}

// distinctRoots drops roots that are inside another root (they would be
// counted twice) and sorts the rest. The input must be clean full paths.
func distinctRoots(roots []string) []string {
	in := append([]string(nil), roots...)
	sort.Slice(in, func(i, j int) bool { return len(in[i]) < len(in[j]) })
	var out []string
	for _, r := range in {
		dup := false
		for _, k := range out {
			if under(r, k) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i]) < strings.ToLower(out[j]) })
	return out
}

// mapRoots keeps the roots that are existing folders, without overlaps.
func mapRoots(roots []string) []string {
	var ok []string
	for _, r := range roots {
		if !filepath.IsAbs(r) {
			continue
		}
		r = filepath.Clean(r)
		if fi, err := os.Stat(r); err == nil && fi.IsDir() {
			ok = append(ok, r)
		}
	}
	return distinctRoots(ok)
}

func isDriveRoot(p string) bool { return len(p) == 3 && p[1] == ':' && p[2] == '\\' }

// Scan maps roots. A running scan is left alone (Cancel ends it).
func (m *SpaceMap) Scan(roots []string) {
	if stop := m.begin(roots); stop != nil {
		m.scan(stop)
	}
}

// begin claims the scan; see FolderScan.begin. nil: running, or no usable root.
func (m *SpaceMap) begin(roots []string) *atomic.Bool {
	roots = mapRoots(roots)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Status == "scanning" || len(roots) == 0 {
		return nil
	}
	m.Status, m.Roots, m.Started, m.stop = "scanning", roots, time.Now(), new(atomic.Bool)
	m.Dirs.Store(0)
	m.FilesN.Store(0)
	m.Bytes.Store(0)
	return m.stop
}

// Cancel stops a running scan; the part read so far is shown.
func (m *SpaceMap) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Status == "scanning" {
		m.stop.Store(true)
	}
}

func (m *SpaceMap) scan(stop *atomic.Bool) {
	m.mu.Lock()
	roots := m.Roots
	m.mu.Unlock()

	var top *mapNode
	var starts []*mapNode
	if len(roots) == 1 {
		top = &mapNode{Name: roots[0], Path: roots[0]}
		starts = []*mapNode{top}
	} else {
		labels := map[string]string{}
		for _, d := range listDrives() {
			labels[strings.ToLower(d.Root)] = d.Label
		}
		allDrives := true
		for _, r := range roots {
			name := filepath.Base(r)
			if isDriveRoot(r) {
				name = r[:2]
				if l := labels[strings.ToLower(r)]; l != "" {
					name += " " + l
				}
			} else {
				allDrives = false
			}
			starts = append(starts, &mapNode{Name: name, Path: r})
		}
		title := "Selected locations"
		if allDrives {
			title = "This PC"
		}
		top = &mapNode{Name: title, Children: starts}
	}

	cut := time.Now().Add(-recentWindow)
	// Same worker-pool pattern as walk(), but building a tree of nodes.
	q := make(chan *mapNode, 1<<16)
	var pending sync.WaitGroup
	push := func(c *mapNode) {
		select {
		case q <- c:
		default:
			go func() { q <- c }()
		}
	}
	var denied atomic.Int64
	do := func(n *mapNode) {
		defer pending.Done()
		if stop.Load() {
			n.Denied = true // not read: it must never look like an empty folder
			return
		}
		ents := readDir(n.Path)
		if ents == nil {
			n.Denied = true
			denied.Add(1)
		}
		m.Dirs.Add(1)
		var tsize [nMapCats]int64
		var tn [nMapCats]int32
		for _, e := range ents {
			if e.link {
				n.links = true
				continue
			}
			p := filepath.Join(n.Path, e.Name())
			if e.dir {
				c := &mapNode{Name: e.Name(), Path: p}
				n.Children = append(n.Children, c)
				pending.Add(1)
				push(c)
				continue
			}
			s, recent, c := e.Size, e.Mod.After(cut), catOf(e.Name())
			n.own += s
			n.ownFiles++
			if recent {
				n.ownNew += s
			}
			tsize[c] += s
			tn[c]++
			if s >= bigFile {
				n.Big = append(n.Big, mapFile{Name: e.Name(), Path: p, Size: float64(s), Modified: e.Mod.Format(time.RFC3339), Cat: mapCats[c], recent: recent, mod: e.Mod})
			}
		}
		for i := range tn {
			if tn[i] > 0 {
				n.types = append(n.types, catSize{size: tsize[i], n: tn[i], cat: uint8(i)})
			}
		}
		m.FilesN.Add(n.ownFiles)
		m.Bytes.Add(n.own)
	}
	for _, s := range starts {
		pending.Add(1)
		q <- s
	}
	for i := 0; i < 32; i++ {
		go func() {
			for n := range q {
				do(n)
			}
		}()
	}
	pending.Wait()
	close(q)

	index := map[string]*mapNode{}
	var sum func(n *mapNode)
	sum = func(n *mapNode) {
		index[strings.ToLower(n.Path)] = n
		n.Total, n.Recent, n.Files = n.own, n.ownNew, n.ownFiles
		for _, c := range n.Children {
			sum(c)
			n.Total += c.Total
			n.Recent += c.Recent
			n.Files += c.Files
		}
		sort.Slice(n.Children, func(i, j int) bool { return n.Children[i].Total > n.Children[j].Total })
		sort.Slice(n.Big, func(i, j int) bool { return n.Big[i].Size > n.Big[j].Size })
	}
	sum(top)

	m.mu.Lock()
	m.Root, m.index, m.insight = top, index, nil
	m.Ms = time.Since(m.Started).Milliseconds()
	m.Status, m.Partial, m.Denied = "done", stop.Load(), int(denied.Load())
	m.Version++
	m.mu.Unlock()
}

// nodeJSON describes a folder. "protected" says why it can't be deleted
// (quickReason is exact here: the walker never enters links). Deletes are
// checked again in full by deletePaths.
func nodeJSON(n *mapNode) map[string]any {
	return map[string]any{"name": n.Name, "path": n.Path, "total": n.Total, "recent": n.Recent, "files": n.Files, "dirs": len(n.Children), "denied": n.Denied, "protected": quickReason(n.Path)}
}

// find returns the node for path, or its nearest mapped parent (a folder
// that was just deleted falls back to its parent). Callers hold m.mu.
func (m *SpaceMap) find(path string) *mapNode {
	if path == "" {
		return m.Root
	}
	for p := filepath.Clean(path); ; {
		if x := m.index[strings.ToLower(p)]; x != nil {
			return x
		}
		parent := filepath.Dir(p)
		if parent == p {
			return m.Root
		}
		p = parent
	}
}

// Remove takes deleted files and folders out of the map, so sizes stay right
// without a rescan. Only folders and the big files the map lists can be
// selected for deletion, so their sizes are known exactly.
func (m *SpaceMap) Remove(paths []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Root == nil || len(paths) == 0 {
		return
	}
	m.insight = nil
	touched := map[*mapNode]bool{}
	defer func() { sortTouched(touched) }()
	shrink := func(start string, total, recent, files int64) { m.shrink(touched, start, total, recent, files) }
	for _, p := range paths {
		p = filepath.Clean(p)
		key, parentPath := strings.ToLower(p), filepath.Dir(p)
		parent := m.index[strings.ToLower(parentPath)]
		if n := m.index[key]; n != nil {
			if parent == nil && m.Root.Path == "" { // one of several mapped roots
				for _, c := range m.Root.Children {
					if c == n {
						parent = m.Root
					}
				}
			}
			if n == m.Root || parent == nil || parent == n {
				continue
			}
			for i, c := range parent.Children {
				if c == n {
					parent.Children = append(parent.Children[:i:i], parent.Children[i+1:]...)
					break
				}
			}
			shrink(parentPath, n.Total, n.Recent, n.Files)
			for k := range m.index {
				if k == key || strings.HasPrefix(k, key+`\`) {
					delete(m.index, k)
				}
			}
			continue
		}
		if parent == nil {
			continue
		}
		for i, f := range parent.Big {
			if !strings.EqualFold(f.Path, p) {
				continue
			}
			s, r := int64(f.Size), int64(0)
			if f.recent {
				r = s
			}
			parent.own -= s
			parent.ownNew -= r
			parent.ownFiles--
			c := mapCatIndex[f.Cat]
			for j := range parent.types {
				if parent.types[j].cat == c {
					parent.types[j].size -= s
					parent.types[j].n--
				}
			}
			parent.Big = append(parent.Big[:i:i], parent.Big[i+1:]...)
			shrink(parentPath, s, r, 1)
			break
		}
	}
}

// shrink subtracts from a folder and every mapped folder above it.
func (m *SpaceMap) shrink(touched map[*mapNode]bool, start string, total, recent, files int64) {
	reachedRoot := false
	for p := start; ; {
		if x := m.index[strings.ToLower(p)]; x != nil {
			x.Total -= total
			x.Recent -= recent
			x.Files -= files
			touched[x] = true
			reachedRoot = reachedRoot || x == m.Root
		}
		parent := filepath.Dir(p)
		if parent == p || len(p) <= len(m.Root.Path) {
			break
		}
		p = parent
	}
	if !reachedRoot { // the "This PC" node above several roots
		m.Root.Total -= total
		m.Root.Recent -= recent
		m.Root.Files -= files
		touched[m.Root] = true
	}
}

// sortTouched keeps "biggest first" where sizes changed.
func sortTouched(touched map[*mapNode]bool) {
	for x := range touched {
		sort.Slice(x.Children, func(i, j int) bool { return x.Children[i].Total > x.Children[j].Total })
	}
}

// Refresh reads one mapped folder again, after a delete that left a part of it.
func (m *SpaceMap) Refresh(path string) {
	path = filepath.Clean(path)
	key := strings.ToLower(path)
	m.mu.Lock()
	known := m.Root != nil && m.index[key] != nil
	m.mu.Unlock()
	if !known {
		return
	}
	sub := &SpaceMap{}
	sub.Scan([]string{path})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Root == nil || sub.Root == nil {
		return
	}
	n := m.index[key]
	if n == nil { // the drive was mapped again meanwhile
		return
	}
	total, recent, files := n.Total-sub.Root.Total, n.Recent-sub.Root.Recent, n.Files-sub.Root.Files
	for k := range m.index {
		if strings.HasPrefix(k, key+`\`) {
			delete(m.index, k)
		}
	}
	for k, x := range sub.index {
		if k != key {
			m.index[k] = x
		}
	}
	name := n.Name
	*n = *sub.Root
	n.Name = name
	n.Total, n.Recent, n.Files = n.Total+total, n.Recent+recent, n.Files+files // shrink takes it off again
	m.insight = nil
	touched := map[*mapNode]bool{}
	m.shrink(touched, path, total, recent, files)
	sortTouched(touched)
}

// MapQuery chooses what the big-file list shows.
type MapQuery struct {
	Path    string
	Deep    bool   // big files anywhere below the folder, not only directly in it
	Cat     string // only this file type
	Insight string // list the items of this insight instead
	Tree    bool   // include the nested sizes for the treemap
}

func (m *SpaceMap) JSON(qr MapQuery) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := map[string]any{"status": m.Status, "dirs": m.Dirs.Load(), "files": m.FilesN.Load(), "bytes": m.Bytes.Load(), "ms": m.Ms, "roots": nonNil(m.Roots),
		"version": m.Version, "partial": m.Partial, "denied": m.Denied}
	if m.Status == "scanning" {
		o["elapsed"] = time.Since(m.Started).Milliseconds()
	}
	if m.Root == nil {
		return o
	}
	n := m.find(qr.Path)
	var kids []map[string]any
	for i, c := range n.Children {
		if i >= 150 {
			break
		}
		kids = append(kids, nodeJSON(c))
	}
	var crumbs []map[string]any
	for p := n.Path; ; {
		if x := m.index[strings.ToLower(p)]; x != nil {
			crumbs = append([]map[string]any{{"name": x.Name, "path": x.Path}}, crumbs...)
		}
		parent := filepath.Dir(p)
		if parent == p || len(p) <= len(m.Root.Path) {
			break
		}
		p = parent
	}
	if m.Root.Path == "" && n != m.Root {
		crumbs = append([]map[string]any{{"name": m.Root.Name, "path": ""}}, crumbs...)
	}

	// File types and big files of the whole folder, from the tree in memory.
	var tsize, tn [nMapCats]int64
	var big []mapFile
	stack := []*mapNode{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, t := range x.types {
			tsize[t.cat] += t.size
			tn[t.cat] += int64(t.n)
		}
		if x == n || qr.Deep {
			for _, f := range x.Big {
				if qr.Cat == "" || f.Cat == qr.Cat {
					big = append(big, f)
				}
			}
		}
		stack = append(stack, x.Children...)
	}
	var types []map[string]any
	for i := range tsize {
		if tn[i] > 0 && tsize[i] > 0 {
			types = append(types, map[string]any{"cat": mapCats[i], "size": tsize[i], "count": tn[i]})
		}
	}
	sort.Slice(types, func(i, j int) bool { return types[i]["size"].(int64) > types[j]["size"].(int64) })
	sort.Slice(big, func(i, j int) bool { return big[i].Size > big[j].Size })
	limit := 40
	if qr.Deep {
		limit = 100
	}
	ins := m.insights()
	var sums []map[string]any
	for _, x := range ins {
		sums = append(sums, map[string]any{"id": x.ID, "name": x.Name, "desc": x.Desc, "size": x.Size, "count": x.Count})
		if x.ID == qr.Insight {
			big, limit = slices.Clone(x.Items), insightItems
		}
	}
	o["insights"], o["insight"] = nonNil(sums), qr.Insight
	if qr.Tree {
		o["tree"] = treeJSON(n, 3, max(1, n.Total/500))
	}
	if len(big) > limit {
		big = big[:limit]
	}
	big = append([]mapFile(nil), big...)
	for i := range big {
		big[i].Protected = quickReason(big[i].Path)
		if !big[i].Dir {
			big[i].Note = fileNote(big[i].Name)
		}
	}
	o["node"], o["children"], o["crumbs"], o["big"], o["own"], o["types"] = nodeJSON(n), nonNil(kids), crumbs, nonNil(big), n.own, nonNil(types)
	o["deep"], o["cat"] = qr.Deep, qr.Cat
	return o
}

// Summary is the state of the map and its insights, for the Overview.
func (m *SpaceMap) Summary() map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := map[string]any{"status": m.Status, "dirs": m.Dirs.Load(), "files": m.FilesN.Load(), "bytes": m.Bytes.Load(), "ms": m.Ms, "roots": nonNil(m.Roots), "partial": m.Partial}
	if m.Status == "scanning" {
		o["elapsed"] = time.Since(m.Started).Milliseconds()
	}
	if m.Root == nil {
		return o
	}
	o["total"], o["recent"] = m.Root.Total, m.Root.Recent
	var sums []map[string]any
	for _, x := range m.insights() {
		sums = append(sums, map[string]any{"id": x.ID, "name": x.Name, "desc": x.Desc, "size": x.Size, "count": x.Count})
	}
	o["insights"] = nonNil(sums)
	return o
}
