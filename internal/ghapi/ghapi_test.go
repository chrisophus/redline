package ghapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A token that would straddle the 300 byte cut must not leak, and the string
// PostJSON returns must keep the whole body for the caller to search.
func TestPostJSONScrubsBeforeCuttingAndKeepsFullBody(t *testing.T) {
	const token = "secret-token-value"
	body := strings.Repeat("x", errBytes-5) + token + " Line could not be resolved"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, body, http.StatusUnprocessableEntity)
	}))
	defer srv.Close()
	t.Setenv(APIEnv, srv.URL)
	t.Setenv(TokenEnv, token)

	out, err := New("").PostJSON("repos/o/r/pulls/1/reviews", []byte(`{}`))
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(out, "Line could not be resolved") {
		t.Fatalf("full body lost: %q", out)
	}
	for _, s := range []string{out, err.Error()} {
		if strings.Contains(s, token) || strings.Contains(s, token[:6]) {
			t.Fatalf("token leaked: %q", s)
		}
	}
}
