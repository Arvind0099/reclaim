// Reclaim: a fast, safe disk cleaner and space analyzer for Windows.
// Copyright (C) 2026 Reclaim contributors. Licensed under GPL-3.0-or-later.
//
// Build: go build -trimpath -ldflags "-s -w -X main.version=1.2.0" -o Reclaim.exe .
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"
)

var (
	version = "dev"                // set at build time
	repo    = "Arvind0099/reclaim" // GitHub owner/name, used by "Check for updates"
)

func main() {
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		os.Exit(runCLI(os.Args[1:]))
	}
	port := flag.Int("port", 8765, "port to listen on (localhost only)")
	noBrowser := flag.Bool("no-browser", false, "don't open the browser")
	demo := flag.Bool("demo", false, "screenshot mode: hide personal items and never delete")
	relaunched := flag.Bool("relaunched", false, "internal: started by 'Restart as admin'")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Usage = func() { fmt.Print(cliHelp) }
	flag.Parse()
	if *showVersion {
		fmt.Println("Reclaim", version)
		return
	}

	app := newApp(*demo)
	var reuse func(port int) bool
	if !*relaunched && !*noBrowser && !*demo {
		reuse = func(p int) bool { return sameInstance(p, app.admin) }
	}
	lns, running, err := listen(*port, *relaunched, reuse)
	if running > 0 {
		url := fmt.Sprintf("http://localhost:%d/", running)
		fmt.Println("\n  Reclaim is already running: opening", url)
		openShell(url)
		return
	}
	if err != nil {
		fmt.Println("Could not open a local port:", err)
		fmt.Println("Press Enter to close.")
		fmt.Scanln()
		return
	}
	srv := newServer(app, lns[0].Addr().(*net.TCPAddr).Port)
	url := fmt.Sprintf("http://localhost:%d/", srv.port)
	fmt.Printf("\n  Reclaim %s is running at %s\n", version, url)
	if app.admin {
		fmt.Println("  Running as administrator: Windows-wide cleanups are available.")
	} else {
		fmt.Println("  Tip: use 'Restart as admin' in the app to also clean Windows folders.")
	}
	if app.demo {
		fmt.Println("  DEMO MODE: personal items are hidden and nothing is ever deleted.")
	}
	fmt.Println("  Keep this window open while you use it. Close it to stop.")

	go app.Scan()
	if !*noBrowser {
		openShell(url)
	}
	hs := &http.Server{Handler: srv.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	for _, ln := range lns {
		go hs.Serve(ln)
	}
	<-srv.stop
	app.finish()
	time.Sleep(300 * time.Millisecond) // let the last response out
	hs.Close()
	fmt.Println("  Stopped.")
}

// sameInstance reports whether a Reclaim of this version is listening on
// port, with at least the rights this one has.
func sameInstance(port int, admin bool) bool {
	c := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := c.Get(fmt.Sprintf("http://127.0.0.1:%d/ping", port))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var p pingInfo
	return json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4096)).Decode(&p) == nil &&
		p.App == "reclaim" && p.Version == version && !p.Demo && (p.Admin || !admin)
}

// listen opens the port on IPv4 and IPv6 loopback, or one of the next ports
// if it is taken. A relaunched (elevated) instance waits for the old one to
// release the same port. When reuse says that a taken port belongs to a
// Reclaim that can be used instead, its number is returned.
func listen(port int, wait bool, reuse func(port int) bool) (lns []net.Listener, running int, err error) {
	try := func(p int) ([]net.Listener, error) {
		ln4, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
		if err != nil {
			return nil, err
		}
		lns := []net.Listener{ln4}
		if ln6, err := net.Listen("tcp", fmt.Sprintf("[::1]:%d", ln4.Addr().(*net.TCPAddr).Port)); err == nil {
			lns = append(lns, ln6)
		}
		return lns, nil
	}
	if wait {
		for i := 0; i < 50; i++ {
			if lns, err = try(port); err == nil {
				return lns, 0, nil
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	for p := port; p < port+10; p++ {
		if lns, err = try(p); err == nil {
			return lns, 0, nil
		}
		if reuse != nil && reuse(p) {
			return nil, p, nil
		}
	}
	return nil, 0, err
}
