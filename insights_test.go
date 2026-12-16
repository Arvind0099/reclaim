package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func insightPaths(m *SpaceMap, root, id string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for _, x := range m.insights() {
		if x.ID == id {
			for _, f := range x.Items {
				out = append(out, strings.TrimPrefix(f.Path, root+`\`))
			}
		}
	}
	return out
}

func TestInsights(t *testing.T) {
	root := tempRoot(t)
	if !pathInApp(root) || pathInApp(`D:\work\shop`) || !pathInApp(`C:\Users\me\scoop\apps`) {
		t.Error("pathInApp is wrong")
	}
	real := pathInApp
	defer func() { pathInApp = real }()
	pathInApp = func(string) bool { return false } // the temp folder is in AppData
	p := func(n string) string { return filepath.Join(root, n) }
	old := daysAgo(500)
	big := func(n string, size int64) {
		mkbig(t, p(n), size)
		setMod(t, p(n), old)
	}
	mkfile(t, p(`proj\node_modules\a\index.js`), 50, old)
	mkfile(t, p(`proj\src\main.js`), 10, old)
	mkfile(t, p(`tools\npm\node_modules\npm\cli.js`), 50, old) // npm itself
	mkfile(t, p(`.vscode\extensions\x\node_modules\y.js`), 50, old)
	big(`Downloads\setup.exe`, 30<<20)
	big(`Downloads\disk.iso`, 25<<20)
	big(`Games\play.exe`, 30<<20) // a program, not an installer
	big(`Videos\film.mkv`, 120<<20)
	big(`vm\disk.vhdx`, 1<<30+1)
	mkdir(t, p(`hollow\a\b`))
	mkdir(t, p(`.config\empty`))
	mkdir(t, p("linked"))
	junction(t, p(`linked\target`), p("proj")) // looks empty, holds a link
	m := &SpaceMap{}
	m.Scan([]string{root})

	for id, want := range map[string][]string{
		"dev":        {`proj\node_modules`},
		"installers": {`Downloads\setup.exe`, `Downloads\disk.iso`},
		"huge":       {`vm\disk.vhdx`},
		"old":        {`vm\disk.vhdx`, `Videos\film.mkv`},
		"empty":      {"hollow"},
	} {
		if got := insightPaths(m, root, id); !eq(got, want) {
			t.Errorf("%s = %q, want %q", id, got, want)
		}
	}
	o := m.JSON(MapQuery{Insight: "huge", Tree: true})
	files := o["big"].([]mapFile)
	if len(files) != 1 || !strings.Contains(files[0].Note, "Virtual disk") {
		t.Errorf("huge files = %+v", files)
	}
	if o["tree"].(treeNode).Size != m.Root.Total {
		t.Error("the treemap must show the whole folder")
	}
	mustBeTemp(t, root, p("hollow"))
	os.RemoveAll(p("hollow"))
	m.Remove([]string{p("hollow")})
	if got := insightPaths(m, root, "empty"); len(got) != 0 {
		t.Errorf("after delete: %q", got)
	}
}

// The parts of every rectangle must add up to it, or the treemap lies.
func TestTreeAddsUp(t *testing.T) {
	root := tempRoot(t)
	for i, n := range []string{`a\x.bin`, `a\b\y.bin`, `a\b\c\z.bin`, `d\q.bin`, "top.bin"} {
		mkfile(t, filepath.Join(root, n), 1000*(i+1), time.Time{})
	}
	mkbig(t, filepath.Join(root, `a\big.bin`), 21<<20)
	m := &SpaceMap{}
	m.Scan([]string{root})
	var check func(n treeNode)
	check = func(n treeNode) {
		if len(n.Kids) == 0 {
			return
		}
		var sum int64
		for _, k := range n.Kids {
			sum += k.Size
			check(k)
		}
		if sum != n.Size {
			t.Errorf("%s: parts add up to %d of %d", n.Name, sum, n.Size)
		}
	}
	for _, least := range []int64{1, 2500, 1 << 20} {
		check(treeJSON(m.Root, 3, least))
	}
}

// A folder in the treemap names the type that fills most of it, also when its
// content is too deep or too small to be drawn.
func TestTreeMainType(t *testing.T) {
	root := tempRoot(t)
	for n, size := range map[string]int{
		`media\a\b\c\d\film.mp4`: 9000, `media\notes.pdf`: 4000,
		`docs\tiny\x.pdf`: 300, `docs\tiny\y.pdf`: 300, `docs\clip.mp4`: 500,
	} {
		mkfile(t, filepath.Join(root, n), size, time.Time{})
	}
	if err := os.Mkdir(filepath.Join(root, "hollow"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &SpaceMap{}
	m.Scan([]string{root})
	for _, depth := range []int{1, 2, 3} {
		got := map[string]string{}
		for _, k := range treeJSON(m.Root, depth, 0).Kids {
			got[k.Name] = k.Cat
		}
		if got["media"] != "Video" || got["docs"] != "Document" || got["hollow"] != "" {
			t.Errorf("depth %d: main types = %q", depth, got)
		}
	}
	if c := treeJSON(m.Root, 3, 1<<20).Cat; c != "Video" {
		t.Errorf("root = %q, want Video", c)
	}
}

func TestMapCancel(t *testing.T) {
	root := tempRoot(t)
	mkfile(t, filepath.Join(root, `a\x`), 10, time.Time{})
	m := &SpaceMap{}
	stop := m.begin([]string{root})
	if stop == nil || m.begin([]string{root}) != nil {
		t.Fatal("one map at a time")
	}
	m.Cancel()
	m.scan(stop)
	if m.Status != "done" || !m.Partial {
		t.Errorf("status %q partial %v", m.Status, m.Partial)
	}
	if got := insightPaths(m, root, "empty"); len(got) != 0 {
		t.Errorf("unread folders were called empty: %q", got)
	}
	m.Scan([]string{root})
	if m.Partial || m.Root.Total != 10 {
		t.Errorf("a new scan: partial %v total %d", m.Partial, m.Root.Total)
	}
}
