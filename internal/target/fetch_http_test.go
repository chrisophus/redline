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

// A PR URL names its own repository. One that disagrees with --repo is refused,
// and one without --repo is read from the repository in the URL.
func TestFetchPRHTTPUsesRepoFromURL(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if strings.HasSuffix(r.URL.Path, "/files") {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `{"number":5,"user":{"login":"ann"}}`)
	}))
	defer srv.Close()
	t.Setenv("PATH", "")
	t.Setenv("REDLINE_GITHUB_API", srv.URL+"/github")

	url := "https://github.com/other/repo/pull/5"
	if _, err := fetchPR(t.TempDir(), url, "o/r"); err == nil {
		t.Fatal("a URL for another repository needs an error")
	}
	if len(paths) != 0 {
		t.Fatalf("no request expected, got %v", paths)
	}
	if _, err := fetchPR(t.TempDir(), url, ""); err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 || paths[0] != "/github/repos/other/repo/pulls/5" {
		t.Fatalf("requests: %v", paths)
	}
}
