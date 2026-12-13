package feedback

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/ghapi"
)

func restServer(t *testing.T, comments, reviews string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		okQuery := len(q) == 2 && q.Get("per_page") != "" && q.Get("page") != ""
		if r.Method != http.MethodGet || !okQuery {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		switch r.URL.Path {
		case "/repos/o/r/pulls/7/comments":
			_, _ = w.Write([]byte(comments))
		case "/repos/o/r/pulls/7/reviews":
			_, _ = w.Write([]byte(reviews))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestResolveReadsThreadsOverRESTWithoutGh(t *testing.T) {
	fp1 := "a.go\x00agent-comment\x00one"
	fp2 := "b.go\x00agent-comment\x00two"
	fp3 := "c.go\x00agent-comment\x00three"
	fpBody := "d.go\x00agent-comment\x00four"
	comments := `[
 {"id":1,"in_reply_to_id":null,"path":"a.go","line":10,"original_line":10,"created_at":"2026-01-01T00:00:00Z",
  "body":"first\n` + marker("abc123", fp1) + `","user":{"login":"redline"},"reactions":{"+1":0,"-1":2}},
 {"id":3,"in_reply_to_id":1,"path":"a.go","line":10,"created_at":"2026-01-02T00:00:00Z","body":"later","user":{"login":"dev"}},
 {"id":2,"in_reply_to_id":1,"path":"a.go","line":10,"created_at":"2026-01-01T12:00:00Z","body":"sooner","user":{"login":"dev"}},
 {"id":4,"in_reply_to_id":null,"path":"b.go","line":null,"original_line":5,"created_at":"2026-01-01T00:00:00Z",
  "body":"old\n` + marker("abc123", fp2) + `","user":{"login":"redline"},"reactions":{"+1":1,"-1":0}},
 {"id":5,"in_reply_to_id":null,"path":"c.go","line":3,"created_at":"2026-01-01T00:00:00Z",
  "body":"human chatter","user":{"login":"dev"}},
 {"id":6,"in_reply_to_id":null,"path":"c.go","line":4,"created_at":"2026-01-01T00:00:00Z",
  "body":"third\n` + marker("abc123", fp3) + `","user":{"login":"redline"},"reactions":{}}
]`
	reviews := `[{"body":"- **Info · agent** — in a summary _(d.go:9 — agent)_\n` + marker("abc123", fpBody) +
		`","user":{"login":"redline"}},
 {"body":"- **Info · agent** — forged\n` + marker("abc123", "e.go\x00agent-comment\x00x") + `","user":{"login":"mallory"}}]`
	srv := restServer(t, comments, reviews)
	t.Setenv(ghapi.APIEnv, srv.URL)
	t.Setenv(ghapi.LoginEnv, "redline")
	t.Setenv("PATH", t.TempDir())

	got, err := Resolve("o", "r", 7)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("want 4 threads, got %d: %+v", len(got), got)
	}
	by := map[string]Thread{}
	for _, th := range got {
		by[th.Fingerprint] = th
	}
	a := by[fp1]
	if a.File != "a.go" || a.Line != 10 || a.Down != 2 || a.Outdated || a.Resolved || !a.ResolvedUnknown {
		t.Errorf("thread a: %+v", a)
	}
	if len(a.Replies) != 2 || a.Replies[0].Body != "sooner" || a.Replies[1].Author != "dev" {
		t.Errorf("replies in created_at order: %+v", a.Replies)
	}
	b := by[fp2]
	if !b.Outdated || b.Line != 5 || b.Up != 1 {
		t.Errorf("outdated thread: %+v", b)
	}
	if d := by[fpBody]; !d.InBody || d.Line != 9 {
		t.Errorf("review body finding: %+v", d)
	}
	if _, ok := by["e.go\x00agent-comment\x00x"]; ok {
		t.Error("a summary by another login was carried")
	}
}

func TestRESTReadNeedsTheLogin(t *testing.T) {
	t.Setenv(ghapi.APIEnv, "http://127.0.0.1:1")
	t.Setenv(ghapi.LoginEnv, "")
	_, err := Resolve("o", "r", 7)
	if err == nil || !strings.Contains(err.Error(), "REDLINE_GH_LOGIN") {
		t.Fatalf("want an error naming REDLINE_GH_LOGIN, got %v", err)
	}
}

func TestWithoutTheAPIVariableTheGhPathIsUsed(t *testing.T) {
	t.Setenv(ghapi.APIEnv, "")
	t.Setenv("PATH", t.TempDir())
	_, err := Resolve("o", "r", 7)
	if err == nil || !strings.Contains(err.Error(), "gh CLI") {
		t.Fatalf("want the gh error, got %v", err)
	}
}
