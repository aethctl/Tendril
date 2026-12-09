// Command tendril is a native GitHub desktop client for Linux.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"gioui.org/app"

	"github.com/aethctl/tendril/internal/ui"
)

var version = "dev"

func main() {
	monitor := flag.Bool("monitor", false, "open the compact development monitor")
	page := flag.String("page", "", "open on a page: home, repositories, changes, history, branches, pullrequests, actions, issues, releases, settings")
	repo := flag.String("repo", "", "open this local repository")
	item := flag.String("open", "", "open a pull request, issue or run: owner/repo#12, an issue or run URL")
	shot := flag.String("screenshot", "", "render the interface to this PNG without a window, then exit")
	size := flag.String("size", "1440x900", "screenshot size in pixels")
	scale := flag.Float64("scale", 1, "screenshot pixels per dp")
	wait := flag.Duration("wait", 20*time.Second, "how long a screenshot waits for data")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("tendril", version)
		return
	}
	log.SetFlags(0)
	log.SetPrefix("tendril: ")

	opts := ui.Options{Version: version, Monitor: *monitor, Page: *page, RepoPath: *repo, Open: *item}
	a, err := ui.New(opts)
	if err != nil {
		log.Fatal(err)
	}
	if *shot != "" {
		var w, h int
		if _, err := fmt.Sscanf(*size, "%dx%d", &w, &h); err != nil {
			log.Fatalf("size %q: want WIDTHxHEIGHT", *size)
		}
		if err := a.Shot(*shot, w, h, float32(*scale), *wait); err != nil {
			log.Fatal(err)
		}
		return
	}
	go func() {
		if err := a.Run(); err != nil {
			log.Print(err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}
