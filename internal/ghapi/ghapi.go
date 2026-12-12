// Package ghapi is how Redline reaches GitHub's REST API: through the gh CLI,
// or, when REDLINE_GITHUB_API is set, over plain HTTP with a bearer token.
//
// The second route is for a sandbox that may not run gh and reaches GitHub
// through a proxy that holds the real token. The caller picks one transport
// once, with New, and asks for paths under repos/<owner>/<name>/. It does not
// care which one answers.
package ghapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/chrisophus/redline/internal/gitx"
)

const (
	// APIEnv is the base address of the HTTP route, for example
	// http://127.0.0.1:8899/github. A request goes to <base>/<path>.
	APIEnv = "REDLINE_GITHUB_API"
	// TokenEnv is the bearer token the HTTP route sends. It is never printed.
	TokenEnv = "REDLINE_GITHUB_TOKEN" //nolint:gosec // G101: the name of a variable, not a credential
	// LoginEnv names the login Redline posts as.
	LoginEnv = "REDLINE_GH_LOGIN"

	// PerPage is the page size the HTTP route asks for. A page shorter than
	// this is the last one.
	PerPage = 100

	// maxPages stops a server that never returns a short page.
	maxPages = 1000
	// errBytes is how much of an error response is shown.
	errBytes = 300
)

// Client is the three things Redline does against GitHub's REST API.
type Client interface {
	// Label names the transport in error messages.
	Label() string
	// GetJSON decodes the JSON answer to GET path into v.
	GetJSON(path string, v any) error
	// GetPages returns every page of a list endpoint, each page as the raw JSON
	// array GitHub sent.
	GetPages(path string) ([]json.RawMessage, error)
	// PostJSON sends body to path. The string is what to show when it fails.
	PostJSON(path string, body []byte) (string, error)
}

// Enabled reports whether REDLINE_GITHUB_API asks for the HTTP route.
func Enabled() bool { return strings.TrimSpace(os.Getenv(APIEnv)) != "" }

// New picks the transport from the environment. dir is where gh runs, which
// matters to it only for a repository it infers; empty means the current one.
func New(dir string) Client {
	if Enabled() {
		return &httpClient{
			base:  strings.TrimRight(strings.TrimSpace(os.Getenv(APIEnv)), "/"),
			token: strings.TrimSpace(os.Getenv(TokenEnv)),
			hc:    &http.Client{Timeout: 60 * time.Second},
		}
	}
	return &ghClient{dir: dir}
}

// All decodes every page of a list endpoint into one slice.
func All[T any](c Client, path string) ([]T, error) {
	pages, err := c.GetPages(path)
	if err != nil {
		return nil, err
	}
	var out []T
	for _, raw := range pages {
		var page []T
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, fmt.Errorf("decode %s: %w", path, err)
		}
		out = append(out, page...)
	}
	return out, nil
}

// ExecError explains a failed gh call. gh writes its diagnosis to stderr,
// which only an *exec.ExitError carries, so anything else (gh missing from
// PATH, a signal) reports the error itself.
func ExecError(path string, err error) error {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if detail := strings.TrimSpace(string(ee.Stderr)); detail != "" {
			return fmt.Errorf("gh api %s: %s", path, detail)
		}
	}
	return fmt.Errorf("gh api %s: %w", path, err)
}

type ghClient struct{ dir string }

func (*ghClient) Label() string { return "gh api" }

func (g *ghClient) GetJSON(path string, v any) error {
	cmd := exec.Command("gh", "api", path)
	cmd.Dir = g.dir
	out, err := cmd.Output()
	if err != nil {
		return ExecError(path, err)
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("decode gh api %s: %w", path, err)
	}
	return nil
}

// GetPages uses --slurp so the pages come back as one array of arrays. Without
// it gh concatenates a separate array per page, which is not valid JSON.
func (g *ghClient) GetPages(path string) ([]json.RawMessage, error) {
	cmd := exec.Command("gh", "api", "--paginate", "--slurp", path)
	cmd.Dir = g.dir
	out, err := cmd.Output()
	if err != nil {
		return nil, ExecError(path, err)
	}
	var pages []json.RawMessage
	if err := json.Unmarshal(out, &pages); err != nil {
		return nil, fmt.Errorf("decode gh api %s: %w", path, err)
	}
	return pages, nil
}

func (g *ghClient) PostJSON(path string, body []byte) (string, error) {
	cmd := exec.Command("gh", "api", "--method", "POST", path, "--input", "-")
	cmd.Dir = g.dir
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

type httpClient struct {
	base, token string
	hc          *http.Client
}

func (*httpClient) Label() string { return "github api" }

func (h *httpClient) GetJSON(path string, v any) error {
	body, status, err := h.do(http.MethodGet, path, nil)
	if err != nil {
		return fmt.Errorf("github api GET %s: %w", path, err)
	}
	if status/100 != 2 {
		return fmt.Errorf("github api GET %s: %s", path, h.failure(status, body))
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("decode github api %s: %w", path, err)
	}
	return nil
}

func (h *httpClient) GetPages(path string) ([]json.RawMessage, error) {
	var pages []json.RawMessage
	for n := 1; n <= maxPages; n++ {
		paged := fmt.Sprintf("%s?per_page=%d&page=%d", path, PerPage, n)
		body, status, err := h.do(http.MethodGet, paged, nil)
		if err != nil {
			return nil, fmt.Errorf("github api GET %s: %w", paged, err)
		}
		if status/100 != 2 {
			return nil, fmt.Errorf("github api GET %s: %s", paged, h.failure(status, body))
		}
		var items []json.RawMessage
		if err := json.Unmarshal(body, &items); err != nil {
			return nil, fmt.Errorf("decode github api %s: %w", paged, err)
		}
		pages = append(pages, json.RawMessage(body))
		if len(items) < PerPage {
			return pages, nil
		}
	}
	return nil, fmt.Errorf("github api GET %s: more than %d pages", path, maxPages)
}

func (h *httpClient) PostJSON(path string, body []byte) (string, error) {
	out, status, err := h.do(http.MethodPost, path, body)
	if err != nil {
		msg := err.Error()
		return msg, fmt.Errorf("github api POST %s: %s", path, msg)
	}
	if status/100 != 2 {
		// The caller matches on the whole body, so only the error is cut short.
		full := h.scrubString(fmt.Sprintf("HTTP %d: %s", status, strings.TrimSpace(string(out))))
		return full, fmt.Errorf("github api POST %s: %s", path, h.failure(status, out))
	}
	return "", nil
}

// do sends one request. An error from net/http can quote the URL, so the token
// is scrubbed from it; the token is only ever in a header, but a proxy that
// echoes headers into a body must not leak it either.
func (h *httpClient) do(method, path string, body []byte) ([]byte, int, error) {
	u := h.base + "/" + strings.TrimLeft(path, "/")
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		return nil, 0, h.scrub(err.Error())
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, 0, h.scrub(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, 0, h.scrub(err.Error())
	}
	return data, resp.StatusCode, nil
}

// failure is the status and the start of the body.
func (h *httpClient) failure(status int, body []byte) string {
	// Scrub the whole body first: cutting first could split the token in two.
	s := h.scrubString(strings.TrimSpace(string(body)))
	if len(s) > errBytes {
		s = s[:errBytes]
	}
	return fmt.Sprintf("HTTP %d: %s", status, s)
}

func (h *httpClient) scrubString(s string) string {
	if h.token != "" {
		s = strings.ReplaceAll(s, h.token, "***")
	}
	return s
}

func (h *httpClient) scrub(s string) error {
	return errors.New(h.scrubString(s))
}

// RepoFromOrigin reads owner and name from the origin remote of the checkout
// at dir, with git. It takes the last two path segments, so an https URL, an
// scp-style git@host:owner/name.git and a proxy URL ending in owner/name all work.
func RepoFromOrigin(dir string) (owner, name string, err error) {
	r, err := gitx.Open(dir)
	if err != nil {
		return "", "", err
	}
	remote, err := r.RemoteURL("origin")
	if err != nil {
		return "", "", fmt.Errorf("read the origin remote (pass --repo OWNER/NAME): %w", err)
	}
	return ParseRepo(remote)
}

// ParseRepo takes OWNER/NAME, or any remote URL that ends in it.
func ParseRepo(s string) (owner, name string, err error) {
	t := strings.TrimSpace(s)
	t = strings.TrimSuffix(strings.TrimRight(t, "/"), ".git")
	if !strings.Contains(t, "://") {
		// scp-style git@host:owner/name
		t = strings.ReplaceAll(t, ":", "/")
	}
	parts := strings.Split(t, "/")
	if len(parts) < 2 || parts[len(parts)-1] == "" || parts[len(parts)-2] == "" {
		return "", "", fmt.Errorf("cannot read owner/name from %q", s)
	}
	return parts[len(parts)-2], parts[len(parts)-1], nil
}
