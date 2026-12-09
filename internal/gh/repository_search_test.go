package gh

import (
	"context"
	"fmt"
	"net/http"
	"testing"
)

func TestRepositorySearch(t *testing.T) {
	c, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search/repositories" || r.URL.Query().Get("q") != "language:go stars:>100" || r.URL.Query().Get("page") != "2" || r.URL.Query().Get("per_page") != "50" {
			t.Errorf("unexpected request %s", r.URL)
		}
		fmt.Fprint(w, `{"total_count":101,"incomplete_results":false,"items":[{"full_name":"owner/repo","stargazers_count":123}]}`)
	})
	result, err := c.SearchRepositories(context.Background(), "language:go stars:>100", 2)
	if err != nil || result.Total != 101 || len(result.Items) != 1 || result.Items[0].FullName != "owner/repo" {
		t.Fatalf("%+v %v", result, err)
	}
}
