package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chrisophus/redline/internal/ghapi"
	"github.com/chrisophus/redline/internal/target"
)

const httpTestToken = "s3cret-token-value"

type seenRequest struct {
	Method, Path, Query, Auth, Body string
}

// githubStub answers the five paths post uses and records every request.
func githubStub(t *testing.T, head string) (*httptest.Server, func() []seenRequest) {
	t.Helper()
	var mu sync.Mutex
	var seen []seenRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = append(seen, seenRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), string(b)})
		mu.Unlock()
		const base = "/github/repos/o/r/pulls/7"
		page := r.URL.Query().Get("page")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == base:
			fmt.Fprintf(w, `{"title":"T","body":"B","head":{"sha":%q}}`, head)
		case r.Method == http.MethodGet && r.URL.Path == base+"/files":
			fmt.Fprint(w, `[{"filename":"a.go","patch":"@@ -10,3 +10,4 @@\n a\n b\n+c\n d"}]`)
		case r.Method == http.MethodGet && r.URL.Path == base+"/comments":
			// A full first page forces a second request.
			if page == "1" {
				items := make([]string, ghapi.PerPage)
				for i := range items {
					items[i] = `{"user":{"login":"someone"},"body":"x"}`
				}
				fmt.Fprintf(w, "[%s]", strings.Join(items, ","))
				return
			}
			fmt.Fprint(w, `[{"user":{"login":"someone"},"body":"y"}]`)
		case r.Method == http.MethodGet && r.URL.Path == base+"/reviews":
			fmt.Fprint(w, `[]`)
		case r.Method == http.MethodPost && r.URL.Path == base+"/reviews":
			fmt.Fprint(w, `{"id":1}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []seenRequest {
		mu.Lock()
		defer mu.Unlock()
		return append([]seenRequest(nil), seen...)
	}
}

// With REDLINE_GITHUB_API set, post never runs gh: PATH holds nothing, and the
// review goes out over HTTP with the bearer token on each request.
func TestPostOverHTTPWithoutGh(t *testing.T) {
	srv, requests := githubStub(t, "deadbeef")
	t.Setenv("PATH", "")
	t.Setenv(ghapi.APIEnv, srv.URL+"/github")
	t.Setenv(ghapi.TokenEnv, httpTestToken)
	t.Setenv(ghapi.LoginEnv, "redline-bot")
	dir := prSession(t)

	var err error
	stderr := captureStderr(t, func() {
		err = cmdPost(opts{out: dir, pr: "7", repo: "o/r", port: 41500})
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stderr, httpTestToken) {
		t.Fatalf("the token is in the output: %q", stderr)
	}

	got := map[string]int{}
	var review seenRequest
	for _, r := range requests() {
		got[r.Method+" "+r.Path]++
		if r.Auth != "Bearer "+httpTestToken {
			t.Errorf("%s %s sent Authorization %q", r.Method, r.Path, r.Auth)
		}
		if r.Method == http.MethodPost {
			review = r
		}
	}
	const base = "/github/repos/o/r/pulls/7"
	want := map[string]int{
		"GET " + base:               1, // the head
		"GET " + base + "/files":    1,
		"GET " + base + "/comments": 2, // one full page, then a short one
		"GET " + base + "/reviews":  1,
		"POST " + base + "/reviews": 1,
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: %d requests, want %d (all: %v)", k, got[k], n, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("unexpected requests: %v", got)
	}
	var req ghReviewRequest
	if err := json.Unmarshal([]byte(review.Body), &req); err != nil {
		t.Fatal(err)
	}
	if req.Event != "COMMENT" {
		t.Fatalf("event %q, want COMMENT", req.Event)
	}
}

// Without a login there is nobody to trust markers from, and the proxy has no
// /user or GraphQL to ask, so the error names the variable. The token stays out
// of every message.
func TestPostOverHTTPNeedsALogin(t *testing.T) {
	srv, requests := githubStub(t, "deadbeef")
	t.Setenv("PATH", "")
	t.Setenv(ghapi.APIEnv, srv.URL+"/github")
	t.Setenv(ghapi.TokenEnv, httpTestToken)
	t.Setenv(ghapi.LoginEnv, "")
	dir := prSession(t)

	var err error
	stderr := captureStderr(t, func() {
		err = cmdPost(opts{out: dir, pr: "7", repo: "o/r", port: 41600})
	})
	if err == nil || !strings.Contains(err.Error(), ghapi.LoginEnv) {
		t.Fatalf("want an error naming %s, got %v", ghapi.LoginEnv, err)
	}
	if strings.Contains(err.Error()+stderr, httpTestToken) {
		t.Fatal("the token is in the output")
	}
	for _, r := range requests() {
		if r.Method == http.MethodPost || strings.Contains(r.Path, "/user") || strings.Contains(r.Path, "graphql") {
			t.Errorf("unexpected request %s %s", r.Method, r.Path)
		}
	}
}

// A refusal shows the status and the start of the body, and never the token,
// even when the server echoes it.
func TestHTTPErrorShowsStatusAndBodyStart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, "token "+httpTestToken+" "+strings.Repeat("x", 1000))
	}))
	defer srv.Close()
	t.Setenv(ghapi.APIEnv, srv.URL)
	t.Setenv(ghapi.TokenEnv, httpTestToken)

	err := ghapi.New("").GetJSON("repos/o/r/pulls/7", &struct{}{})
	if err == nil {
		t.Fatal("a 403 must be an error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "HTTP 403") || strings.Contains(msg, httpTestToken) {
		t.Fatalf("bad message: %s", msg)
	}
	if strings.Count(msg, "x") > 300 {
		t.Fatalf("more than 300 bytes of body: %d", len(msg))
	}
}

func TestParseRepoReadsRemoteForms(t *testing.T) {
	for in, want := range map[string]string{
		"o/r":                           "o/r",
		"https://github.com/o/r.git":    "o/r",
		"git@github.com:o/r.git":        "o/r",
		"http://127.0.0.1:8899/git/o/r": "o/r",
	} {
		o, r, err := ghapi.ParseRepo(in)
		if err != nil || o+"/"+r != want {
			t.Errorf("%s: got %s/%s, %v", in, o, r, err)
		}
	}
	if _, _, err := ghapi.ParseRepo("nope"); err == nil {
		t.Error("a bare word names no repository")
	}
}

// The pull request URL the session recorded wins over the origin remote, which
// can be a fork. Origin is used only when the session has no usable URL.
func TestPostRepoPrefersSessionURL(t *testing.T) {
	t.Setenv(ghapi.APIEnv, "http://127.0.0.1:1/github")
	tgt := &target.Target{PR: &target.PullRequest{Number: 7, URL: "https://github.com/up/stream/pull/7"}}
	owner, repo, err := postRepo(opts{}, tgt)
	if err != nil || owner != "up" || repo != "stream" {
		t.Fatalf("got %q/%q, %v; want up/stream", owner, repo, err)
	}
	owner, repo, err = postRepo(opts{repo: "o/r"}, tgt)
	if err != nil || owner != "o" || repo != "r" {
		t.Fatalf("--repo: got %q/%q, %v; want o/r", owner, repo, err)
	}
}
