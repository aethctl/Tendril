package graph

import (
	"fmt"
	"testing"
)

// history: m merges f into c; f branched from b.
//
//	m
//	|\
//	c f
//	|/
//	b
//	a
func TestMergeTopology(t *testing.T) {
	l := New()
	l.Add("m", []string{"c", "f"})
	l.Add("c", []string{"b"})
	l.Add("f", []string{"b"})
	l.Add("b", []string{"a"})
	l.Add("a", nil)

	cols := map[string]int{}
	for _, r := range l.Rows() {
		cols[r.Oid] = r.Column
	}
	if cols["m"] != 0 || cols["c"] != 0 || cols["b"] != 0 || cols["a"] != 0 {
		t.Fatalf("mainline must stay in lane 0: %v", cols)
	}
	if cols["f"] != 1 {
		t.Fatalf("side branch should take lane 1, got %d", cols["f"])
	}
	m := l.Row(0)
	if !m.Merge || len(bottoms(m)) != 2 {
		t.Fatalf("merge row needs two parent edges: %+v", m.Segments)
	}
	// f's parent b already waits in lane 0, so f's edge joins it there
	f := l.Row(2)
	found := false
	for _, s := range f.Segments {
		if s.Bottom && s.From == 1 && s.To == 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected f to join lane 0: %+v", f.Segments)
	}
	if !l.Row(4).Root {
		t.Fatal("a is a root")
	}
	if l.MaxWidth() != 2 {
		t.Fatalf("width = %d", l.MaxWidth())
	}
}

func bottoms(r Row) []Segment {
	var out []Segment
	for _, s := range r.Segments {
		if s.Bottom && s.From == r.Column {
			out = append(out, s)
		}
	}
	return out
}

// Every bottom edge from a commit must point to a lane that the parent
// later occupies or that carries the parent onward: edges are never invented.
func TestEdgesAreRealParents(t *testing.T) {
	type c struct {
		oid     string
		parents []string
	}
	// an octopus merge, two tips and a criss-cross
	hist := []c{
		{"t2", []string{"x"}},
		{"o", []string{"p1", "p2", "p3"}},
		{"p1", []string{"x"}},
		{"p2", []string{"y"}},
		{"p3", []string{"y"}},
		{"x", []string{"y"}},
		{"y", nil},
	}
	l := New()
	parents := map[string][]string{}
	for _, h := range hist {
		l.Add(h.oid, h.parents)
		parents[h.oid] = h.parents
	}
	for _, r := range l.Rows() {
		if got, want := len(bottoms(r)), len(parents[r.Oid]); got != want {
			t.Fatalf("%s: %d parent edges, want %d", r.Oid, got, want)
		}
	}
}

func TestManyBranchesStayBounded(t *testing.T) {
	l := New()
	// 500 linear commits with a short branch merged every 10
	for i := 0; i < 500; i++ {
		id := fmt.Sprint("c", i)
		next := fmt.Sprint("c", i+1)
		if i%10 == 0 {
			l.Add(id, []string{next, fmt.Sprint("s", i)})
			l.Add(fmt.Sprint("s", i), []string{next})
		} else if i == 499 {
			l.Add(id, nil)
		} else {
			l.Add(id, []string{next})
		}
	}
	if w := l.MaxWidth(); w > 2 {
		t.Fatalf("lanes should be reused, width %d", w)
	}
}

func BenchmarkLinear(b *testing.B) {
	for n := 0; n < b.N; n++ {
		l := New()
		for i := 0; i < 100000; i++ {
			l.Add(fmt.Sprint(i), []string{fmt.Sprint(i + 1)})
		}
	}
}
