package target

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// With REDLINE_GITHUB_API set, the pull request comes from GET pulls/<n> and
// its files from GET pulls/<n>/files, and gh is not on PATH.
func TestFetchPRReadsOverHTTP(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer tok" {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/github/repos/o/r/pulls/7":
			fmt.Fprint(w, `{"number":7,"title":"T","body":"B","html_url":"https://github.com/o/r/pull/7","draft":true,
				"user":{"login":"ann"},"base":{"ref":"main","sha":"b1"},"head":{"ref":"feat","sha":"h1"}}`)
		case "/github/repos/o/r/pulls/7/files":
			fmt.Fprint(w, `[{"filename":"a.go"},{"filename":"b.go"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("PATH", "")
	t.Setenv("REDLINE_GITHUB_API", srv.URL+"/github")
	t.Setenv("REDLINE_GITHUB_TOKEN", "tok")

	pr, err := fetchPR(t.TempDir(), "7", "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 7 || pr.Author != "ann" || pr.HeadRefOid != "h1" || pr.BaseRefName != "main" || !pr.Draft ||
		strings.Join(pr.Files, ",") != "a.go,b.go" {
		t.Fatalf("got %+v", pr)
	}
	if len(paths) != 2 {
		t.Fatalf("requests: %v", paths)
	}
	if _, err := fetchPR(t.TempDir(), "not-a-number", "o/r"); err == nil {
		t.Fatal("a non-number needs an error")
	}
}
