package ui

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/aethctl/tendril/internal/appearance"
	"github.com/aethctl/tendril/internal/xdg"
)

// paletteDirs are the folders whose files can change Tendril's colours.
func paletteDirs() []string {
	seen := map[string]bool{}
	var dirs []string
	add := func(d string) {
		if !seen[d] {
			seen[d] = true
			dirs = append(dirs, d)
		}
	}
	for _, p := range appearance.MatugenCandidates() {
		add(filepath.Dir(p))
	}
	add(filepath.Join(xdg.ConfigHome(), "ryoku"))
	add(xdg.ConfigDir())
	return dirs
}

// watchFiles calls fn, coalesced over 150 ms, whenever a file in one of the
// folders is written, moved in or removed. It uses inotify, so it costs
// nothing while nothing changes. Folders that do not exist are skipped.
func watchFiles(ctx context.Context, dirs []string, fn func()) {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return
	}
	defer syscall.Close(fd)
	watched := 0
	for _, d := range dirs {
		if _, err := os.Stat(d); err != nil {
			continue
		}
		if _, err := syscall.InotifyAddWatch(fd, d, syscall.IN_CLOSE_WRITE|syscall.IN_MOVED_TO|syscall.IN_DELETE|syscall.IN_CREATE); err == nil {
			watched++
		}
	}
	if watched == 0 {
		return
	}
	buf := make([]byte, 4096)
	var pending time.Time
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		// poll the descriptor without busy-waiting
		fds := &syscall.FdSet{}
		fds.Bits[fd/64] |= 1 << (uint(fd) % 64)
		tv := syscall.Timeval{Sec: 0, Usec: 300000}
		n, err := syscall.Select(fd+1, fds, nil, nil, &tv)
		if err != nil && err != syscall.EINTR {
			return
		}
		if n > 0 {
			for {
				m, err := syscall.Read(fd, buf)
				if m <= 0 || err != nil {
					break
				}
			}
			pending = time.Now()
		}
		if !pending.IsZero() && time.Since(pending) > 150*time.Millisecond {
			pending = time.Time{}
			fn()
		}
	}
}
