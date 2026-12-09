package gh

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestRunHeadSHA(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("head_sha") != "abc123" || q.Get("branch") != "main" || q.Get("per_page") != "100" {
			t.Errorf("unexpected query %v", q)
		}
		fmt.Fprint(w, `{"workflow_runs":[{"id":42,"head_sha":"abc123","head_branch":"main","event":"push"}]}`)
	})
	runs, err := c.Runs(context.Background(), "owner/repo", RunFilter{HeadSHA: "abc123", Branch: "main", PerPage: 100})
	if err != nil || len(runs) != 1 || runs[0].HeadSHA != "abc123" {
		t.Fatalf("%v %v", runs, err)
	}
}
