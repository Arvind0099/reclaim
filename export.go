package main

// Export: every list in the app can be saved as CSV or JSON.

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

type table struct {
	name string // file name without extension
	cols []string
	rows [][]any
}

func (t *table) add(cells ...any) { t.rows = append(t.rows, cells) }

// csvCell formats one value. File names are chosen by others: a name such as
// "=HYPERLINK(…)" must not become a formula when the file is opened in Excel.
func csvCell(v any) string {
	switch x := v.(type) {
	case string:
		if x != "" && strings.ContainsRune("=+-@\t\r", rune(x[0])) {
			return "'" + x
		}
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return fmt.Sprint(v)
}

func (t *table) writeCSV(w io.Writer) error {
	io.WriteString(w, "\xef\xbb\xbf") // tells Excel it's UTF-8
	c := csv.NewWriter(w)
	c.UseCRLF = true
	c.Write(t.cols)
	line := make([]string, len(t.cols))
	for _, r := range t.rows {
		for i, v := range r {
			line[i] = csvCell(v)
		}
		c.Write(line)
	}
	c.Flush()
	return c.Error()
}

func (t *table) writeJSON(w io.Writer) error {
	out := make([]map[string]any, len(t.rows))
	for i, r := range t.rows {
		m := make(map[string]any, len(r))
		for k, v := range r {
			m[t.cols[k]] = v
		}
		out[i] = m
	}
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	return e.Encode(out)
}

// export builds the table for one list. id selects the folder analysis or search.
func (a *App) export(what string, id int) (*table, error) {
	day := time.Now().Format("2006-01-02")
	t := &table{name: "reclaim-" + what + "-" + day}
	switch what {
	case "cleanup":
		t.cols = []string{"id", "category", "name", "risk", "size", "needs_admin", "status"}
		a.mu.Lock()
		for _, x := range a.order {
			s := a.items[x.ID]
			t.add(x.ID, x.Cat, x.Name, x.Risk, s.Size, x.Admin, s.Status)
		}
		a.mu.Unlock()
	case "folder", "dups":
		d := a.folders.Get(id)
		if d == nil {
			return nil, errString("this analysis is no longer open")
		}
		d.mu.Lock()
		files, groups := d.all, d.DupGroups
		d.mu.Unlock()
		if what == "folder" {
			t.cols = []string{"path", "size", "modified", "type"}
			for _, f := range files {
				t.add(f.Path, f.Size, f.mod.Format(time.RFC3339), f.Cat)
			}
			break
		}
		t.cols = []string{"set", "size", "path", "modified"}
		for i, g := range groups {
			for _, f := range g.Files {
				t.add(i+1, g.Size, f.Path, f.Modified)
			}
		}
	case "search":
		s := a.searches.Get(id)
		if s == nil {
			return nil, errString("this search is no longer open")
		}
		s.mu.Lock()
		hits := s.hits
		s.mu.Unlock()
		t.cols = []string{"path", "folder", "size", "modified", "type"}
		for _, h := range hits {
			t.add(h.Path, h.Dir, h.Size, h.Modified, h.Cat)
		}
	case "insights":
		a.smap.mu.Lock()
		t.cols = []string{"list", "path", "size", "type"}
		for _, x := range a.smap.insights() {
			for _, f := range x.Items {
				t.add(x.Name, f.Path, f.Size, f.Cat)
			}
		}
		a.smap.mu.Unlock()
	case "history":
		t.cols = []string{"date", "source", "action", "item", "size"}
		for _, h := range loadHistory() {
			for _, x := range h.Items {
				t.add(h.Date, h.Source, h.Action, a.hide(x.Name), x.Freed)
			}
		}
	case "audit":
		t.cols = []string{"time", "user", "admin", "source", "action", "target", "size", "ok", "error"}
		for _, e := range readAudit(0, "") {
			t.add(e.Time, a.hide(e.User), e.Admin, e.Source, e.Action, a.hide(e.Target), e.Size, e.OK, e.Error)
		}
	default:
		return nil, errString("nothing to export")
	}
	return t, nil
}
