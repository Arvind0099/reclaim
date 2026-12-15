package main

// Space map: walks the whole C: drive in parallel and keeps a tree of folder
// sizes, plus how much was written in the last 7 days (what is growing).

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type mapFile struct {
	Name     string  `json:"name"`
	Path     string  `json:"path"`
	Size     float64 `json:"size"`
	Modified string  `json:"modified"`
}

type mapNode struct {
	Name     string
	Path     string
	Children []*mapNode
	Big      []mapFile // files >= 20 MB directly in this folder
	own      int64     // bytes of files directly here
	ownNew   int64
	ownFiles int64
	Total    int64
	Recent   int64
	Files    int64
	Denied   bool
}

type SpaceMap struct {
	mu      sync.Mutex
	Root    *mapNode
	index   map[string]*mapNode
	Status  string
	Dirs    atomic.Int64
	FilesN  atomic.Int64
	Bytes   atomic.Int64
	Started time.Time
	Ms      int64
}

func (m *SpaceMap) Scan(root string) {
	m.mu.Lock()
	if m.Status == "scanning" {
		m.mu.Unlock()
		return
	}
	m.Status = "scanning"
	m.Started = time.Now()
	m.Dirs.Store(0)
	m.FilesN.Store(0)
	m.Bytes.Store(0)
	m.mu.Unlock()

	cut := time.Now().Add(-7 * 24 * time.Hour)
	rootNode := &mapNode{Name: root, Path: root}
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
	do := func(n *mapNode) {
		defer pending.Done()
		ents := readDir(n.Path)
		if ents == nil {
			n.Denied = true
		}
		m.Dirs.Add(1)
		for _, e := range ents {
			if e.link {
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
			s := e.Size
			n.own += s
			n.ownFiles++
			if e.Mod.After(cut) {
				n.ownNew += s
			}
			if s >= 20<<20 {
				n.Big = append(n.Big, mapFile{Name: e.Name(), Path: p, Size: float64(s), Modified: e.Mod.Format(time.RFC3339)})
			}
		}
		m.FilesN.Add(n.ownFiles)
		m.Bytes.Add(n.own)
	}
	pending.Add(1)
	q <- rootNode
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
	sum(rootNode)

	m.mu.Lock()
	m.Root, m.index = rootNode, index
	m.Ms = time.Since(m.Started).Milliseconds()
	m.Status = "done"
	m.mu.Unlock()
}

func nodeJSON(n *mapNode) map[string]any {
	return map[string]any{"name": n.Name, "path": n.Path, "total": n.Total, "recent": n.Recent, "files": n.Files, "dirs": len(n.Children), "denied": n.Denied}
}

func (m *SpaceMap) JSON(path string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	o := map[string]any{"status": m.Status, "dirs": m.Dirs.Load(), "files": m.FilesN.Load(), "bytes": m.Bytes.Load(), "ms": m.Ms}
	if m.Status == "scanning" {
		o["elapsed"] = time.Since(m.Started).Milliseconds()
	}
	if m.Root == nil {
		return o
	}
	n := m.Root
	if path != "" {
		if x := m.index[strings.ToLower(filepath.Clean(path))]; x != nil {
			n = x
		}
	}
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
	big := n.Big
	if len(big) > 40 {
		big = big[:40]
	}
	o["node"], o["children"], o["crumbs"], o["big"], o["own"] = nodeJSON(n), nonNil(kids), crumbs, nonNil(big), n.own
	return o
}
