// Package graph lays out commit history as lanes, one row per commit, from
// commits in topological order (every child before its parents). It is
// incremental: rows are added as git streams them, so the layout of a huge
// history costs only what has been read. Every edge drawn is a real
// parent link; nothing is invented to make the picture tidier.
package graph

// Segment is a line inside one row, between lane columns. Top segments run
// from the row's top edge to its middle, bottom segments from the middle to
// the bottom edge. A segment with From == To is a straight pass.
type Segment struct {
	From, To int
	Color    int
	Bottom   bool
}

// Row is one commit's place in the graph.
type Row struct {
	Oid      string
	Column   int
	Color    int
	Merge    bool // two or more parents
	Root     bool // no parents
	Width    int  // lanes in use across this row
	Segments []Segment
}

// Layout holds the lanes between rows.
type Layout struct {
	lanes  []string // the commit each lane expects next; "" is free
	colors []int
	next   int // next colour index
	rows   []Row
	index  map[string]int // oid to row
}

// New returns an empty layout.
func New() *Layout { return &Layout{index: map[string]int{}} }

// Rows returns every row laid out so far.
func (l *Layout) Rows() []Row { return l.rows }

// Len is the number of rows.
func (l *Layout) Len() int { return len(l.rows) }

// Row returns row i.
func (l *Layout) Row(i int) Row { return l.rows[i] }

// Find returns the row of a commit.
func (l *Layout) Find(oid string) (int, bool) {
	i, ok := l.index[oid]
	return i, ok
}

// MaxWidth is the widest row so far.
func (l *Layout) MaxWidth() int {
	w := 0
	for _, r := range l.rows {
		w = max(w, r.Width)
	}
	return w
}

func (l *Layout) free() int {
	for i, oid := range l.lanes {
		if oid == "" {
			return i
		}
	}
	l.lanes = append(l.lanes, "")
	l.colors = append(l.colors, 0)
	return len(l.lanes) - 1
}

func (l *Layout) newColor() int {
	c := l.next
	l.next++
	return c
}

// Add lays out the next commit. parents are in git's order: the first parent
// continues the commit's lane, so a branch's mainline stays straight.
func (l *Layout) Add(oid string, parents []string) Row {
	before := append([]string(nil), l.lanes...)
	beforeColors := append([]int(nil), l.colors...)

	// The commit takes the first lane that expects it, or a free one when it
	// is a branch tip nothing below has pointed at yet.
	col := -1
	for i, want := range l.lanes {
		if want == oid {
			col = i
			break
		}
	}
	tip := col < 0
	if tip {
		col = l.free()
		l.colors[col] = l.newColor()
	}
	row := Row{Oid: oid, Column: col, Color: l.colors[col], Merge: len(parents) > 1, Root: len(parents) == 0}

	// Top half: lanes arriving at this commit bend into its column, every
	// other occupied lane passes straight through.
	for i, want := range before {
		if want == "" {
			continue
		}
		if want == oid {
			row.Segments = append(row.Segments, Segment{From: i, To: col, Color: beforeColors[i]})
			if i != col {
				l.lanes[i] = "" // that lane ends here
			}
		} else {
			row.Segments = append(row.Segments, Segment{From: i, To: i, Color: beforeColors[i]})
		}
	}

	// The commit's own lane now waits for its first parent.
	l.lanes[col] = ""
	var targets []int
	for pi, p := range parents {
		existing := -1
		for i, want := range l.lanes {
			if want == p {
				existing = i
				break
			}
		}
		switch {
		case existing >= 0:
			targets = append(targets, existing) // join a lane already waiting
		case pi == 0:
			l.lanes[col] = p
			targets = append(targets, col)
		default:
			j := l.free()
			l.lanes[j] = p
			l.colors[j] = l.newColor()
			targets = append(targets, j)
		}
	}

	// Bottom half: lines from the commit to each parent's lane, and the
	// straight continuation of every lane that passed through.
	for _, t := range targets {
		row.Segments = append(row.Segments, Segment{From: col, To: t, Color: l.colors[t], Bottom: true})
	}
	for i, want := range before {
		if want != "" && want != oid && l.lanes[i] == want {
			row.Segments = append(row.Segments, Segment{From: i, To: i, Color: l.colors[i], Bottom: true})
		}
	}

	// Trim free lanes at the right so the graph narrows again.
	for len(l.lanes) > 0 && l.lanes[len(l.lanes)-1] == "" {
		l.lanes = l.lanes[:len(l.lanes)-1]
		l.colors = l.colors[:len(l.colors)-1]
	}
	row.Width = max(len(before), len(l.lanes), col+1)
	l.index[oid] = len(l.rows)
	l.rows = append(l.rows, row)
	return row
}
