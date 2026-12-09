// Package logview reads a GitHub Actions job log from disk without holding
// it in memory: one pass records where each line starts and what kind of
// line it is, and the interface reads only the lines it shows.
package logview

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Kind classifies a line by GitHub's workflow command markers.
type Kind uint8

const (
	Plain    Kind = iota
	Group         // ##[group]
	EndGroup      // ##[endgroup]
	Error         // ##[error]
	Warning       // ##[warning]
	Notice        // ##[notice]
	Command       // ##[command]
	Debug         // ##[debug]
)

// MaxLineBytes is the most of one line kept for display.
const MaxLineBytes = 4096

// Fold is a ##[group] block: its title line and the last line inside it.
type Fold struct {
	Start, End int
	Title      string
	HasError   bool
}

// Log is an indexed log file.
type Log struct {
	f       *os.File
	offsets []int64 // start of each line, plus the end of the file
	kinds   []Kind
	times   []int64 // unix seconds of each line's timestamp, 0 when absent
	folds   []Fold
	errors  []int
	mu      sync.Mutex
	block   []byte // a cached window of the file
	blockAt int64
}

const blockSize = 256 << 10

// Open indexes the log at path.
func Open(ctx context.Context, path string) (*Log, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	l := &Log{f: f, blockAt: -1}
	if err := l.index(ctx); err != nil {
		f.Close()
		return nil, err
	}
	return l, nil
}

// Close releases the file.
func (l *Log) Close() error { return l.f.Close() }

func (l *Log) index(ctx context.Context) error {
	r := bufio.NewReaderSize(l.f, 1<<20)
	var off int64
	var open []int // stack of fold indexes
	for n := 0; ; n++ {
		if n%65536 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := r.ReadSlice('\n')
		size := int64(len(line))
		if errors.Is(err, bufio.ErrBufferFull) {
			// an overlong line: keep its head for classifying, skip the rest
			line = append([]byte(nil), line[:min(len(line), MaxLineBytes)]...)
			for errors.Is(err, bufio.ErrBufferFull) {
				var more []byte
				more, err = r.ReadSlice('\n')
				size += int64(len(more))
			}
		}
		if size == 0 && err != nil {
			break
		}
		i := len(l.offsets)
		l.offsets = append(l.offsets, off)
		off += size
		ts, text := splitTime(line)
		l.times = append(l.times, ts)
		k := classify(text)
		l.kinds = append(l.kinds, k)
		switch k {
		case Group:
			l.folds = append(l.folds, Fold{Start: i, End: -1, Title: strings.TrimSpace(string(text[len("##[group]"):]))})
			open = append(open, len(l.folds)-1)
		case EndGroup:
			if len(open) > 0 {
				l.folds[open[len(open)-1]].End = i
				open = open[:len(open)-1]
			}
		case Error:
			l.errors = append(l.errors, i)
			for _, g := range open {
				l.folds[g].HasError = true
			}
		}
		if err != nil {
			break
		}
	}
	for _, g := range open {
		l.folds[g].End = len(l.offsets) - 1
	}
	l.offsets = append(l.offsets, off)
	return nil
}

// splitTime removes GitHub's leading "2026-12-08T06:00:00.1234567Z " stamp.
func splitTime(line []byte) (int64, []byte) {
	line = bytes.TrimRight(line, "\r\n")
	line = bytes.TrimPrefix(line, []byte{0xef, 0xbb, 0xbf})
	if len(line) > 28 && line[4] == '-' && line[10] == 'T' {
		if sp := bytes.IndexByte(line[:min(len(line), 40)], ' '); sp > 0 {
			if t, err := time.Parse(time.RFC3339Nano, string(line[:sp])); err == nil {
				return t.Unix(), line[sp+1:]
			}
		}
	}
	return 0, line
}

func classify(text []byte) Kind {
	if bytes.HasPrefix(text, []byte("[command]")) {
		return Command
	}
	if !bytes.HasPrefix(text, []byte("##[")) {
		return Plain
	}
	for _, m := range []struct {
		p string
		k Kind
	}{{"##[group]", Group}, {"##[endgroup]", EndGroup}, {"##[error]", Error}, {"##[warning]", Warning}, {"##[notice]", Notice}, {"##[command]", Command}, {"##[debug]", Debug}} {
		if bytes.HasPrefix(text, []byte(m.p)) {
			return m.k
		}
	}
	return Plain
}

// Len is the number of lines.
func (l *Log) Len() int { return len(l.kinds) }

// Kind is line i's kind.
func (l *Log) Kind(i int) Kind { return l.kinds[i] }

// Time is line i's timestamp, zero when it had none.
func (l *Log) Time(i int) time.Time {
	if l.times[i] == 0 {
		return time.Time{}
	}
	return time.Unix(l.times[i], 0)
}

// Folds are the ##[group] blocks in order.
func (l *Log) Folds() []Fold { return l.folds }

// Errors are the lines of ##[error] annotations.
func (l *Log) Errors() []int { return l.errors }

// Line returns line i without its timestamp and marker, cut to
// MaxLineBytes.
func (l *Log) Line(i int) string {
	if i < 0 || i >= l.Len() {
		return ""
	}
	start, end := l.offsets[i], l.offsets[i+1]
	if end-start > MaxLineBytes {
		end = start + MaxLineBytes
	}
	raw := l.read(start, end)
	_, text := splitTime(raw)
	for _, p := range []string{"##[group]", "##[endgroup]", "##[error]", "##[warning]", "##[notice]", "##[command]", "##[debug]", "[command]"} {
		if bytes.HasPrefix(text, []byte(p)) {
			text = text[len(p):]
			break
		}
	}
	return stripANSI(string(text))
}

func (l *Log) read(start, end int64) []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.blockAt < 0 || start < l.blockAt || end > l.blockAt+int64(len(l.block)) {
		at := start &^ (blockSize - 1)
		size := int64(blockSize)
		if end-at > size {
			size = end - at
		}
		buf := make([]byte, size)
		n, err := l.f.ReadAt(buf, at)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil
		}
		l.block, l.blockAt = buf[:n], at
	}
	lo, hi := start-l.blockAt, end-l.blockAt
	if hi > int64(len(l.block)) {
		hi = int64(len(l.block))
	}
	if lo > hi {
		return nil
	}
	out := make([]byte, hi-lo)
	copy(out, l.block[lo:hi])
	return out
}

// stripANSI removes terminal colour sequences.
func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && (s[j] < 0x40 || s[j] > 0x7e) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Search returns the lines containing query, case-insensitively, reading
// the file once from disk. At most limit matches are returned.
func (l *Log) Search(ctx context.Context, query string, limit int) ([]int, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return nil, nil
	}
	f, err := os.Open(l.f.Name())
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	var out []int
	for i := 0; i < l.Len(); i++ {
		if i%8192 == 0 && ctx.Err() != nil {
			return out, ctx.Err()
		}
		n := l.offsets[i+1] - l.offsets[i]
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			break
		}
		_, text := splitTime(buf)
		if bytes.Contains(bytes.ToLower(text), []byte(q)) {
			out = append(out, i)
			if len(out) >= limit {
				break
			}
		}
	}
	return out, nil
}

// StepLines gives the first line of each step, by matching line timestamps
// to the steps' start times. Steps without a start get -1.
func (l *Log) StepLines(starts []time.Time) []int {
	out := make([]int, len(starts))
	for s, at := range starts {
		out[s] = -1
		if at.IsZero() {
			continue
		}
		for i, t := range l.times {
			if t != 0 && t >= at.Unix() {
				out[s] = i
				break
			}
		}
	}
	return out
}

// Prune removes logs in dir not used for maxAge.
func Prune(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > maxAge {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}
