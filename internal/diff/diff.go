// Package diff parses unified diffs from git and from GitHub into files,
// hunks and lines, and builds partial patches for staging selected lines.
package diff

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// Kind is what a line does.
type Kind uint8

const (
	Context Kind = iota
	Added
	Deleted
	NoNewline // "\ No newline at end of file"
)

// Line is one line of a hunk with its numbers on each side (0 when absent).
type Line struct {
	Kind Kind
	Old  int
	New  int
	Text string
}

// Hunk is one @@ block.
type Hunk struct {
	OldStart, OldLines int
	NewStart, NewLines int
	Section            string // the text after the second @@
	Lines              []Line
}

// File is one file's diff.
type File struct {
	OldPath   string
	NewPath   string
	Status    byte // A, D, M, R, C
	Binary    bool
	Mode      string // "new file mode 100755" and similar notes
	Hunks     []Hunk
	Added     int
	Deleted   int
	Truncated bool // the file had more lines than the limit
}

// Path is the file's current name.
func (f File) Path() string {
	if f.NewPath != "" && f.NewPath != "/dev/null" {
		return f.NewPath
	}
	return f.OldPath
}

// MaxLines caps the lines kept for one file, so a generated or minified file
// never floods memory. Callers show the rest on demand.
const MaxLines = 20000

// Parse reads `git diff` output with headers.
func Parse(text []byte) []File {
	var files []File
	var cur *File
	var hunk *Hunk
	var oldN, newN int
	flush := func() {
		if cur != nil && hunk != nil {
			cur.Hunks = append(cur.Hunks, *hunk)
		}
		hunk = nil
	}
	count := 0
	for _, raw := range splitLines(text) {
		line := string(raw)
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			files = append(files, File{Status: 'M'})
			cur = &files[len(files)-1]
			count = 0
			a, b := splitGitPaths(strings.TrimPrefix(line, "diff --git "))
			cur.OldPath, cur.NewPath = a, b
			continue
		case cur == nil:
			continue
		}
		if hunk == nil || !(len(line) > 0 && (line[0] == ' ' || line[0] == '+' || line[0] == '-' || line[0] == '\\')) || strings.HasPrefix(line, "--- ") && hunk.Lines == nil {
			switch {
			case strings.HasPrefix(line, "@@"):
				flush()
				h, ok := parseHeader(line)
				if !ok {
					continue
				}
				hunk = &h
				oldN, newN = h.OldStart, h.NewStart
				continue
			case strings.HasPrefix(line, "new file mode"):
				cur.Status, cur.Mode = 'A', line
				continue
			case strings.HasPrefix(line, "deleted file mode"):
				cur.Status, cur.Mode = 'D', line
				continue
			case strings.HasPrefix(line, "rename from "):
				cur.Status, cur.OldPath = 'R', strings.TrimPrefix(line, "rename from ")
				continue
			case strings.HasPrefix(line, "rename to "):
				cur.NewPath = strings.TrimPrefix(line, "rename to ")
				continue
			case strings.HasPrefix(line, "copy from "):
				cur.Status, cur.OldPath = 'C', strings.TrimPrefix(line, "copy from ")
				continue
			case strings.HasPrefix(line, "copy to "):
				cur.NewPath = strings.TrimPrefix(line, "copy to ")
				continue
			case strings.HasPrefix(line, "old mode"), strings.HasPrefix(line, "new mode"):
				cur.Mode = strings.TrimSpace(cur.Mode + " " + line)
				continue
			case strings.HasPrefix(line, "Binary files ") || line == "GIT binary patch":
				cur.Binary = true
				continue
			case strings.HasPrefix(line, "--- "):
				if p := strings.TrimPrefix(line, "--- "); p == "/dev/null" {
					cur.Status = 'A'
				} else {
					cur.OldPath = trimPrefixPath(p, "a/")
				}
				continue
			case strings.HasPrefix(line, "+++ "):
				if p := strings.TrimPrefix(line, "+++ "); p == "/dev/null" {
					cur.Status = 'D'
				} else {
					cur.NewPath = trimPrefixPath(p, "b/")
				}
				continue
			}
			if hunk == nil {
				continue
			}
		}
		if count >= MaxLines {
			cur.Truncated = true
			continue
		}
		count++
		addLine(cur, hunk, line, &oldN, &newN)
	}
	flush()
	return files
}

// ParsePatch reads a headerless patch (GitHub's "patch" field) for one file.
func ParsePatch(path, patch string) File {
	f := File{OldPath: path, NewPath: path, Status: 'M'}
	var hunk *Hunk
	var oldN, newN int
	count := 0
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "@@") {
			if hunk != nil {
				f.Hunks = append(f.Hunks, *hunk)
			}
			h, ok := parseHeader(line)
			if !ok {
				hunk = nil
				continue
			}
			hunk = &h
			oldN, newN = h.OldStart, h.NewStart
			continue
		}
		if hunk == nil || line == "" {
			continue
		}
		if count >= MaxLines {
			f.Truncated = true
			continue
		}
		count++
		addLine(&f, hunk, line, &oldN, &newN)
	}
	if hunk != nil {
		f.Hunks = append(f.Hunks, *hunk)
	}
	return f
}

func addLine(f *File, h *Hunk, line string, oldN, newN *int) {
	if line == "" {
		line = " "
	}
	switch line[0] {
	case '+':
		h.Lines = append(h.Lines, Line{Kind: Added, New: *newN, Text: line[1:]})
		*newN++
		f.Added++
	case '-':
		h.Lines = append(h.Lines, Line{Kind: Deleted, Old: *oldN, Text: line[1:]})
		*oldN++
		f.Deleted++
	case '\\':
		h.Lines = append(h.Lines, Line{Kind: NoNewline, Text: strings.TrimPrefix(line, "\\ ")})
	default:
		h.Lines = append(h.Lines, Line{Kind: Context, Old: *oldN, New: *newN, Text: line[1:]})
		*oldN++
		*newN++
	}
}

// parseHeader reads "@@ -a,b +c,d @@ section".
func parseHeader(line string) (Hunk, bool) {
	rest := strings.TrimPrefix(line, "@@ ")
	end := strings.Index(rest, " @@")
	if end < 0 {
		return Hunk{}, false
	}
	ranges := strings.Fields(rest[:end])
	if len(ranges) != 2 {
		return Hunk{}, false
	}
	h := Hunk{Section: strings.TrimSpace(rest[end+3:])}
	var ok1, ok2 bool
	h.OldStart, h.OldLines, ok1 = parseRange(strings.TrimPrefix(ranges[0], "-"))
	h.NewStart, h.NewLines, ok2 = parseRange(strings.TrimPrefix(ranges[1], "+"))
	return h, ok1 && ok2
}

func parseRange(s string) (start, n int, ok bool) {
	a, b, has := strings.Cut(s, ",")
	start, err := strconv.Atoi(a)
	if err != nil {
		return 0, 0, false
	}
	n = 1
	if has {
		if n, err = strconv.Atoi(b); err != nil {
			return 0, 0, false
		}
	}
	return start, n, true
}

func splitLines(b []byte) [][]byte {
	b = bytes.TrimSuffix(b, []byte("\n"))
	if len(b) == 0 {
		return nil
	}
	return bytes.Split(b, []byte("\n"))
}

func trimPrefixPath(p, prefix string) string {
	p = strings.TrimSuffix(p, "\t")
	if strings.HasPrefix(p, "\"") {
		if u, err := strconv.Unquote(p); err == nil {
			p = u
		}
	}
	return strings.TrimPrefix(p, prefix)
}

// splitGitPaths reads "a/x b/y" from a diff --git line, quoted or not.
func splitGitPaths(s string) (string, string) {
	if strings.HasPrefix(s, "\"") {
		if end := strings.Index(s[1:], "\" "); end >= 0 {
			a := trimPrefixPath(s[:end+2], "a/")
			return a, trimPrefixPath(strings.TrimSpace(s[end+3:]), "b/")
		}
	}
	// unquoted paths with spaces are ambiguous; split in the middle where
	// both halves name the same path, which is the common case
	if half := len(s) / 2; len(s)%2 == 1 && s[half] == ' ' {
		return trimPrefixPath(s[:half], "a/"), trimPrefixPath(s[half+1:], "b/")
	}
	if i := strings.Index(s, " b/"); i >= 0 {
		return trimPrefixPath(s[:i], "a/"), trimPrefixPath(s[i+1:], "b/")
	}
	return s, s
}

// Selection marks lines of one hunk by their index in Hunk.Lines.
type Selection map[int]bool

// BuildPatch writes a patch that carries only the selected changed lines of
// the given hunks (a nil selection takes the whole hunk). With reverse it
// builds the patch for `git apply --reverse`, used to unstage lines: the
// unselected side that must stay is kept as context.
func BuildPatch(f File, hunks map[int]Selection, reverse bool) ([]byte, error) {
	if f.Binary {
		return nil, fmt.Errorf("%s is binary; stage the whole file", f.Path())
	}
	var b bytes.Buffer
	oldPath, newPath := "a/"+f.OldPath, "b/"+f.NewPath
	if f.Status == 'A' {
		oldPath = "/dev/null"
	}
	if f.Status == 'D' {
		newPath = "/dev/null"
	}
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", f.OldPath, f.NewPath)
	if f.Status == 'A' && f.Mode != "" {
		b.WriteString(f.Mode + "\n")
	}
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", oldPath, newPath)
	any := false
	delta := 0 // net lines added by the hunks already written
	for hi, h := range f.Hunks {
		sel, ok := hunks[hi]
		if !ok {
			continue
		}
		var body bytes.Buffer
		oldCount, newCount, changed := 0, 0, false
		for li, l := range h.Lines {
			take := sel == nil || sel[li]
			switch l.Kind {
			case Context:
				body.WriteString(" " + l.Text + "\n")
				oldCount++
				newCount++
			case Added:
				switch {
				case take:
					body.WriteString("+" + l.Text + "\n")
					newCount++
					changed = true
				case reverse:
					body.WriteString(" " + l.Text + "\n")
					oldCount++
					newCount++
				}
			case Deleted:
				switch {
				case take:
					body.WriteString("-" + l.Text + "\n")
					oldCount++
					changed = true
				case !reverse:
					body.WriteString(" " + l.Text + "\n")
					oldCount++
					newCount++
				}
			case NoNewline:
				body.WriteString("\\ " + l.Text + "\n")
			}
		}
		if !changed {
			continue
		}
		any = true
		// Forward patches apply to the index, which the old side numbers
		// exactly; reverse patches are matched on their new side, which is
		// the index too. The other side follows from what came before.
		var oldStart, newStart int
		if reverse {
			newStart = h.NewStart
			oldStart = newStart - delta
		} else {
			oldStart = h.OldStart
			newStart = oldStart + delta
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		b.Write(body.Bytes())
		delta += newCount - oldCount
	}
	if !any {
		return nil, fmt.Errorf("select at least one changed line")
	}
	return b.Bytes(), nil
}
