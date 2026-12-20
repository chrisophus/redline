package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/review"
)

func TestFailureExitCodes(t *testing.T) {
	full := errors.New(`400 Bad Request {"error":{"message":"You have reached your specified API usage limits."}}`)
	for _, tc := range []struct {
		name string
		err  error
		code int
		last string
	}{
		{"usage limit", &review.ProviderError{Class: review.ClassUsageLimit, API: "anthropic", Model: "m", Regain: "2027-01-01 00:00 UTC", Err: full},
			3, "the provider's usage limit is reached; access returns 2027-01-01 00:00 UTC (anthropic, m)"},
		{"rate limit", &review.ProviderError{Class: review.ClassRateLimit, Attempts: 3, Err: full}, 4, "the provider's rate limit still applied after 3 tries"},
		{"overloaded", &review.ProviderError{Class: review.ClassOverloaded, Attempts: 3, Err: full}, 4, "the provider was overloaded for 3 tries"},
		{"wrapped", fmt.Errorf("all 2 samples failed: %w", &review.ProviderError{Class: review.ClassUsageLimit, Err: full}), 3, "the provider's usage limit is reached"},
		{"other", errors.New("boom"), 1, "boom"},
	} {
		lines, code := failure(tc.err)
		if code != tc.code {
			t.Errorf("%s: exit %d, want %d", tc.name, code, tc.code)
		}
		if last := lines[len(lines)-1]; !strings.HasPrefix(last, tc.last) || len(last) > 120 {
			t.Errorf("%s: last line %q, want it to start %q and stay short", tc.name, last, tc.last)
		}
		if tc.code != 1 && (len(lines) != 2 || !strings.Contains(lines[0], "usage limits")) {
			t.Errorf("%s: the full answer must come before the summary: %q", tc.name, lines)
		}
	}
}
