package review

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The body a host got on 2026-12-19, with the ids dropped.
const usageLimitBody = `{"type":"error","error":{"type":"invalid_request_error","message":` +
	`"You have reached your specified API usage limits. You will regain access on 2027-01-01 at 00:00 UTC."},` +
	`"request_id":"req_1"}`

type answer struct {
	// quote is text from the answer that the error must still carry.
	quote   string
	status  int
	body    string
	headers map[string]string
}

var providerAnswers = map[Class]answer{
	ClassUsageLimit: {status: 400, body: usageLimitBody, quote: "You have reached your specified API usage limits"},
	ClassRateLimit: {quote: "per-minute rate limit", status: 429, headers: map[string]string{"Retry-After-Ms": "5"},
		body: `{"type":"error","error":{"type":"rate_limit_error","message":"Number of request tokens has exceeded your per-minute rate limit"}}`},
	ClassOverloaded: {quote: "Overloaded", status: 529, body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`},
}

// openAIAnswers are the same three on the chat completions wire. The usage
// limit there is a 429 whose type is insufficient_quota.
var openAIAnswers = map[Class]answer{
	ClassUsageLimit: {quote: "You exceeded your current quota", status: 429, body: `{"error":{"message":"You exceeded your current quota, please check your plan and billing details.","type":"insufficient_quota"}}`},
	ClassRateLimit:  providerAnswers[ClassRateLimit],
	ClassOverloaded: {quote: "The server is overloaded", status: 503, body: `{"error":{"message":"The server is overloaded","type":"server_error"}}`},
}

func answering(t *testing.T, a answer) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		for k, v := range a.headers {
			w.Header().Set(k, v)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(a.status)
		_, _ = io.WriteString(w, a.body)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func fastRetries(t *testing.T) {
	t.Helper()
	old := sendBackoff
	sendBackoff = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { sendBackoff = old })
}

func TestProviderAnswersAreClassifiedRetriedAndSummarised(t *testing.T) {
	fastRetries(t)
	for _, wire := range []struct {
		api     string
		answers map[Class]answer
	}{{APIAnthropic, providerAnswers}, {APIOpenAI, openAIAnswers}} {
		for class, a := range wire.answers {
			t.Run(wire.api+" "+string(class), func(t *testing.T) {
				srv, hits := answering(t, a)
				_, err := Run(context.Background(), smallInput(), Options{
					API: wire.api, BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-5", Synopsis: true,
				})
				var pe *ProviderError
				if !errors.As(err, &pe) {
					t.Fatalf("err = %v, want a ProviderError", err)
				}
				if pe.Class != class {
					t.Errorf("class = %q, want %q", pe.Class, class)
				}
				wantHits, wantExit := int32(sendAttempts), ExitRetryable
				if class == ClassUsageLimit {
					wantHits, wantExit = 1, ExitUsageLimit
				}
				if hits.Load() != wantHits {
					t.Errorf("the provider was called %d time(s), want %d", hits.Load(), wantHits)
				}
				if pe.ExitCode() != wantExit {
					t.Errorf("exit code %d, want %d", pe.ExitCode(), wantExit)
				}
				sum := pe.Summary()
				if len(sum) > 140 || strings.Contains(sum, "--no-synopsis") || strings.Contains(sum, "{") {
					t.Errorf("summary is not a short line about the cause: %q", sum)
				}
				if !strings.Contains(sum, wire.api) || !strings.Contains(sum, "claude-sonnet-5") {
					t.Errorf("summary names neither the wire nor the model: %q", sum)
				}
				if strings.Contains(err.Error(), "--no-synopsis") {
					t.Errorf("advice that cannot help is still in the error: %v", err)
				}
				if !strings.Contains(err.Error(), a.quote) {
					t.Errorf("the provider's own answer is missing from the error: %v", err)
				}
			})
		}
	}
}

func TestUsageLimitSummaryNamesWhenAccessReturns(t *testing.T) {
	fastRetries(t)
	srv, _ := answering(t, providerAnswers[ClassUsageLimit])
	_, err := Run(context.Background(), smallInput(), Options{
		BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-5", Synopsis: true,
	})
	var pe *ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v", err)
	}
	want := "the provider's usage limit is reached; access returns 2027-01-01 00:00 UTC (anthropic, claude-sonnet-5)"
	if pe.Summary() != want {
		t.Errorf("summary = %q, want %q", pe.Summary(), want)
	}
}

func TestRetryAfterSetsTheWait(t *testing.T) {
	old := sendBackoff
	sendBackoff = []time.Duration{time.Hour, time.Hour}
	defer func() { sendBackoff = old }()
	srv, _ := answering(t, providerAnswers[ClassRateLimit])
	var said []string
	_, _ = Run(context.Background(), smallInput(), Options{
		BaseURL: srv.URL, APIKey: "k", Model: "claude-sonnet-5",
		Progress: func(s string) { said = append(said, s) },
	})
	joined := strings.Join(said, "\n")
	if !strings.Contains(joined, "sending it again in 5ms") {
		t.Errorf("the retry did not wait as long as retry-after-ms said:\n%s", joined)
	}
}

func TestAnswersThatAreNotOneOfTheThreeStayPlain(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{400, `{"error":{"message":"Invalid schema"}}`},
		{401, `{"error":{"message":"Incorrect API key"}}`},
		{404, `{"error":{"message":"model not found"}}`},
	} {
		srv, hits := answering(t, answer{status: tc.status, body: tc.body})
		_, err := Run(context.Background(), smallInput(), Options{
			API: APIOpenAI, BaseURL: srv.URL, APIKey: "k", Model: "m",
		})
		var pe *ProviderError
		if err == nil || errors.As(err, &pe) {
			t.Errorf("%d: err = %v, want a plain error", tc.status, err)
		}
		if hits.Load() != 1 {
			t.Errorf("%d: sent %d times, want once", tc.status, hits.Load())
		}
	}
}

func TestRecordKeepsTheClassOfAFailedRun(t *testing.T) {
	dir := t.TempDir()
	if err := Record(dir, &Result{Model: "m", ProviderClass: ClassUsageLimit}); err != nil {
		t.Fatal(err)
	}
	rows, err := ReadLedger(dir)
	if err != nil || len(rows) != 1 || rows[0].ProviderClass != ClassUsageLimit {
		t.Fatalf("rows = %+v, err = %v", rows, err)
	}
	if s := Summarize(rows); s.Count != 0 {
		t.Errorf("a refused call counted as a review: %+v", s)
	}
}
