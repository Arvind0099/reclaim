package main

// Insights: what is usually worth a look in a mapped drive, found in the tree
// the Space map already holds, so they cost no extra disk reads. Also the
// nested sizes for the treemap.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Insight is one list of candidates. Nothing is ever selected automatically.
type Insight struct {
	ID    string
	Name  string
	Desc  string
	Size  int64
	Count int
	Items []mapFile
}

const (
	insightItems = 300       // listed per insight
	hugeFile     = 1 << 30   // "huge files"
	oldBigFile   = 100 << 20 // "big and untouched"
	growingMin   = 1 << 30   // "growing folders": written in the last 7 days
	month, year  = 30 * 24 * time.Hour, 365 * 24 * time.Hour
)

// fileNote warns about files that are more than they look.
func fileNote(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".vhdx", ".vhd", ".avhdx", ".vmdk", ".vdi", ".qcow2":
		return "Virtual disk: can hold a whole virtual machine, WSL or Docker system"
	case ".pst", ".ost":
		return "Outlook mail data"
	case ".gguf", ".safetensors", ".ckpt":
		return "AI model"
	}
	return ""
}

// devDirs are folders that build tools create again by themselves.
var devDirs = map[string]bool{
	"node_modules": true, "__pycache__": true, ".next": true, ".nuxt": true, ".parcel-cache": true, ".turbo": true,
	".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true, ".dart_tool": true, ".angular": true, ".svelte-kit": true,
	"bower_components": true, ".gradle": true, ".cxx": true, ".expo": true,
}

// appArea reports whether a folder belongs to installed programs or tools
// rather than to the user. What looks like build output there is part of an
// app: deleting an editor's or npm's own node_modules would break it.
func appArea(name string) bool {
	l := strings.ToLower(name)
	switch l {
	case "appdata", "programs", "scoop", "chocolatey", "portableapps", "xampp", "laragon", "flutter", "steamapps", "node_modules", "site-packages", "resources":
		return true
	}
	return strings.HasPrefix(l, ".") || strings.HasPrefix(l, "nodejs") || strings.HasPrefix(l, "nvm") || strings.HasPrefix(l, "node-v") || strings.HasPrefix(l, "npm")
}

// pathInApp: is p below a folder that belongs to programs? (A variable, because
// the test folders are.)
var pathInApp = func(p string) bool {
	for _, part := range strings.Split(p, `\`) {
		if part != "" && appArea(part) {
			return true
		}
	}
	return false
}

// isInstaller recognises setup files by type and place. A big .exe on its own
// may just be a program, so it must sit in a download folder or say "setup".
func isInstaller(f mapFile) bool {
	l := strings.ToLower(f.Path)
	name := filepath.Base(l)
	dropped := strings.Contains(l, `\downloads\`) || strings.Contains(l, `\desktop\`)
	switch filepath.Ext(name) {
	case ".iso", ".msi", ".msix", ".msixbundle", ".appx":
		return true
	case ".img", ".esd":
		return dropped
	case ".exe":
		return dropped || strings.Contains(name, "setup") || strings.Contains(name, "install")
	}
	return false
}

// insights returns the lists, computed once per scan. Callers hold m.mu.
func (m *SpaceMap) insights() []Insight {
	if m.insight != nil || m.Root == nil {
		return m.insight
	}
	now := time.Now()
	dev := Insight{ID: "dev", Name: "Developer leftovers", Desc: "node_modules and build caches inside your projects. They come back with the next install or build."}
	inst := Insight{ID: "installers", Name: "Old installers", Desc: "Setup files and disk images of 20 MB or more, untouched for a month."}
	huge := Insight{ID: "huge", Name: "Huge files", Desc: "Single files of 1 GB or more."}
	old := Insight{ID: "old", Name: "Big and forgotten", Desc: "Files of 100 MB or more that have not changed for a year."}
	grow := Insight{ID: "growing", Name: "Growing folders", Desc: "Folders where 1 GB or more was written in the last 7 days."}
	empty := Insight{ID: "empty", Name: "Empty folders", Desc: "Folders with nothing in them, not even in their sub-folders."}
	addFile := func(x *Insight, f mapFile) {
		x.Size += int64(f.Size)
		x.Count++
		x.Items = append(x.Items, f)
	}
	addDir := func(x *Insight, n *mapNode, size int64) {
		x.Size += size
		x.Count++
		x.Items = append(x.Items, mapFile{Name: n.Name, Path: n.Path, Size: float64(size), Cat: "Folder", Dir: true})
	}

	profile := filepath.Clean(os.Getenv("USERPROFILE"))
	isDev := func(n *mapNode) bool { // ~\.gradle and the like are a tool's home, not a project's cache
		return devDirs[strings.ToLower(n.Name)] && !strings.EqualFold(filepath.Dir(n.Path), profile)
	}
	var visit func(n *mapNode, inApp bool)
	visit = func(n *mapNode, inApp bool) {
		if n.Path != "" && !isDriveRoot(n.Path) {
			if len(n.Path) < 24 && quickReason(n.Path+`\x`) != "" { // Windows, Program Files, ProgramData
				return
			}
			if !inApp && n != m.Root && isDev(n) && n.Total > 0 && quickReason(n.Path) == "" {
				addDir(&dev, n, n.Total)
				return
			}
			if !inApp && n != m.Root && n.Files == 0 && trulyEmpty(n) && !appArea(n.Name) && quickReason(n.Path) == "" {
				addDir(&empty, n, 0)
				return
			}
		}
		if n.Recent >= growingMin && n.Path != "" {
			deepest := true // the change is not mostly in one sub-folder
			for _, c := range n.Children {
				if c.Recent >= growingMin && c.Recent*10 >= n.Recent*8 {
					deepest = false
					break
				}
			}
			if deepest && !isDriveRoot(n.Path) {
				grow.Size = max(grow.Size, n.Recent) // folders can contain each other: don't add them up
				grow.Count++
				grow.Items = append(grow.Items, mapFile{Name: n.Name, Path: n.Path, Size: float64(n.Recent), Total: n.Total, Cat: "Folder", Dir: true})
			}
		}
		for _, f := range n.Big {
			if quickReason(f.Path) != "" {
				continue
			}
			age := now.Sub(f.mod)
			if f.Size >= hugeFile {
				addFile(&huge, f)
			}
			if inApp {
				continue
			}
			if age > month && isInstaller(f) {
				addFile(&inst, f)
			}
			if f.Size >= oldBigFile && age > year {
				addFile(&old, f)
			}
		}
		for _, c := range n.Children {
			if n.Path == "" { // one of several mapped roots
				visit(c, pathInApp(c.Path))
			} else {
				visit(c, inApp || appArea(c.Name) && !isDev(c))
			}
		}
	}
	visit(m.Root, pathInApp(m.Root.Path))

	m.insight = []Insight{}
	for _, x := range []Insight{dev, inst, huge, old, grow, empty} {
		if x.Count == 0 {
			continue
		}
		sort.Slice(x.Items, func(i, j int) bool { return x.Items[i].Size > x.Items[j].Size })
		m.insight = append(m.insight, x)
	}
	return m.insight
}

// trulyEmpty reports whether everything in n was read and none of it holds a
// link. Together with Files == 0 that means nothing is in there.
func trulyEmpty(n *mapNode) bool {
	if n.Denied || n.links {
		return false
	}
	for _, c := range n.Children {
		if !trulyEmpty(c) {
			return false
		}
	}
	return true
}

// treeNode is one rectangle of the treemap. Short names: hundreds are sent.
type treeNode struct {
	Name string     `json:"n"`
	Path string     `json:"p,omitempty"`
	Size int64      `json:"s"`
	Dir  bool       `json:"d,omitempty"`
	Cat  string     `json:"c,omitempty"` // file type; for a folder the one that fills most of it
	Lock string     `json:"x,omitempty"` // why it can't be deleted
	Kids []treeNode `json:"k,omitempty"`
}

// treeJSON returns n with its content down to depth levels. Everything
// smaller than least is summed up as one "other" part.
func treeJSON(n *mapNode, depth int, least int64) treeNode {
	var types [nMapCats]int64
	return treePart(n, depth, least, &types)
}

// addTypes adds the bytes of every file type anywhere below n.
func (n *mapNode) addTypes(sum *[nMapCats]int64) {
	for _, t := range n.types {
		sum[t.cat] += t.size
	}
	for _, c := range n.Children {
		c.addTypes(sum)
	}
}

// treePart builds one folder of the treemap and adds its types to up, so the
// whole tree is walked only once.
func treePart(n *mapNode, depth int, least int64, up *[nMapCats]int64) treeNode {
	var types [nMapCats]int64
	defer func() {
		for i, s := range types {
			up[i] += s
		}
	}()
	out := treeNode{Name: n.Name, Path: n.Path, Size: n.Total, Dir: true, Lock: quickReason(n.Path)}
	if depth == 0 {
		n.addTypes(&types)
		out.Cat = mainType(&types)
		return out
	}
	for _, t := range n.types {
		types[t.cat] += t.size
	}
	rest := n.own
	for _, f := range n.Big {
		if s := int64(f.Size); s >= least {
			out.Kids = append(out.Kids, treeNode{Name: f.Name, Path: f.Path, Size: s, Cat: f.Cat, Lock: quickReason(f.Path)})
			rest -= s
		}
	}
	for _, c := range n.Children {
		if c.Total >= least {
			out.Kids = append(out.Kids, treePart(c, depth-1, least, &types))
		} else {
			rest += c.Total
			c.addTypes(&types)
		}
	}
	sort.Slice(out.Kids, func(i, j int) bool { return out.Kids[i].Size > out.Kids[j].Size })
	if rest > 0 && len(out.Kids) > 0 {
		out.Kids = append(out.Kids, treeNode{Name: "Smaller items", Size: rest})
	}
	out.Cat = mainType(&types)
	return out
}

// mainType names the type with the most bytes, or "" when there are none.
func mainType(sum *[nMapCats]int64) string {
	best := 0
	for i, s := range sum {
		if s > sum[best] {
			best = i
		}
	}
	if sum[best] <= 0 {
		return ""
	}
	return mapCats[best]
}
