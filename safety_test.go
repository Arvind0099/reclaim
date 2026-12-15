package main

import "testing"

// The Downloads delete endpoint must only accept paths strictly inside Downloads.
func TestInside(t *testing.T) {
	root := `C:\Users\me\Downloads`
	cases := map[string]bool{
		`C:\Users\me\Downloads\a.zip`:          true,
		`c:\users\me\downloads\Sub\b.iso`:      true,
		`C:\Users\me\Downloads`:                false, // the folder itself
		`C:\Users\me\Downloads\`:               false,
		`C:\Users\me\Downloads2\x`:             false, // sibling with same prefix
		`C:\Users\me\Downloads\..\Documents\x`: false, // traversal
		`C:\Users\me\Downloads\..`:             false,
		`C:\Windows\win.ini`:                   false,
		``:                                     false,
	}
	for p, want := range cases {
		if got := inside(p, root); got != want {
			t.Errorf("inside(%q) = %v, want %v", p, got, want)
		}
	}
}
