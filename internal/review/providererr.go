package review

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
)

// Class names why a provider refused a call, for the causes a caller acts on
// differently from a bad request.
type Class string

const (
	// ClassUsageLimit means the account or key has no usage left. Sending the
	// call again cannot help until a person raises the limit or it resets.
	ClassUsageLimit Class = "usage-limit"
	// ClassRateLimit is a 429 that is not a usage limit: too many requests or
	// tokens in a window. It clears by itself.
	ClassRateLimit Class = "rate-limit"
	// ClassOverloaded is 529 or 503: the provider has no capacity right now.
	ClassOverloaded Class = "overloaded"
)

// Exit codes for a run that ended on a provider's answer. Every other error
// exits 1.
const (
	ExitUsageLimit = 3
	ExitRetryable  = 4
)

// ProviderError is a provider's answer that Redline recognises as one of the
// three classes. Its text is the original error's, so the full answer still
// prints; Summary is the short line that leads with the cause.
type ProviderError struct {
	Class  Class
	Status int
	// API and Model say which wire and model the call went to.
	API, Model string
	// RetryAfter is what the answer asked for, zero when it did not say.
	RetryAfter time.Duration
	// Regain is when access returns, as the provider wrote it, for a usage
	// limit whose message says.
	Regain string
	// Attempts is how many times the call was sent before giving up.
	Attempts int
	Err      error
}

func (e *ProviderError) Error() string { return e.Err.Error() }
func (e *ProviderError) Unwrap() error { return e.Err }

// ExitCode is the process exit code for a run that ended on this error.
func (e *ProviderError) ExitCode() int {
	if e.Class == ClassUsageLimit {
		return ExitUsageLimit
	}
	return ExitRetryable
}

// Retryable reports whether sending the same call again can succeed.
func (e *ProviderError) Retryable() bool { return e.Class != ClassUsageLimit }

// Summary is the one line a run ends on.
func (e *ProviderError) Summary() string {
	where := ""
	if e.API != "" || e.Model != "" {
		where = " (" + strings.Trim(e.API+", "+e.Model, ", ") + ")"
	}
	switch e.Class {
	case ClassUsageLimit:
		s := "the provider's usage limit is reached"
		if e.Regain != "" {
			s += "; access returns " + e.Regain
		}
		return s + where
	case ClassRateLimit:
		return fmt.Sprintf("the provider's rate limit still applied after %d tries%s", max(e.Attempts, 1), where)
	default:
		return fmt.Sprintf("the provider was overloaded for %d tries%s", max(e.Attempts, 1), where)
	}
}

// httpStatusError is a non-200 from the OpenAI wire, kept with its status so
// it can be classified. Its text is what the wire has always printed.
type httpStatusError struct {
	Status     int
	Body       string
	RetryAfter time.Duration
	msg        string
}

func (e *httpStatusError) Error() string { return e.msg }

var regainPattern = regexp.MustCompile(`regain access on (\d{4}-\d{2}-\d{2}) at (\d{1,2}:\d{2}) UTC`)

// classifyAnswer decides the class of a provider's answer from its status and
// body. ok is false for anything that is not one of the three.
func classifyAnswer(status int, body string) (Class, bool) {
	b := strings.ToLower(body)
	switch {
	case strings.Contains(b, "insufficient_quota"),
		strings.Contains(b, "usage limit"),
		status == http.StatusBadRequest && strings.Contains(b, "credit balance is too low"),
		status == http.StatusTooManyRequests && (strings.Contains(b, "quota") ||
			strings.Contains(b, "billing") || strings.Contains(b, "credit balance")):
		return ClassUsageLimit, true
	case status == http.StatusTooManyRequests:
		return ClassRateLimit, true
	case status == 529, status == http.StatusServiceUnavailable,
		strings.Contains(b, "overloaded_error"):
		return ClassOverloaded, true
	}
	return "", false
}

// parseRetryAfter reads retry-after-ms, then retry-after as seconds or as an
// HTTP date. Zero means the answer named no wait.
func parseRetryAfter(h http.Header) time.Duration {
	if ms, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Retry-After-Ms")), 64); err == nil && ms > 0 {
		return time.Duration(ms * float64(time.Millisecond))
	}
	v := strings.TrimSpace(h.Get("Retry-After"))
	if s, err := strconv.ParseFloat(v, 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// ClassifyProviderError wraps err in a ProviderError when it is one of the
// three classes, and returns it unchanged otherwise. It is safe to call twice.
func ClassifyProviderError(err error, api, model string) error {
	if err == nil {
		return nil
	}
	if api == "" {
		api = APIAnthropic
	}
	var pe *ProviderError
	if errors.As(err, &pe) {
		if pe.API == "" {
			pe.API = api
		}
		if pe.Model == "" {
			pe.Model = model
		}
		return err
	}
	var (
		status int
		body   string
		wait   time.Duration
	)
	var ae *anthropic.Error
	var he *httpStatusError
	switch {
	case errors.As(err, &ae):
		status = ae.StatusCode
		body = ae.Error()
		if ae.Response != nil {
			wait = parseRetryAfter(ae.Response.Header)
		}
	case errors.As(err, &he):
		status, body, wait = he.Status, he.Body, he.RetryAfter
	default:
		return err
	}
	class, ok := classifyAnswer(status, body)
	if !ok {
		return err
	}
	out := &ProviderError{Class: class, Status: status, API: api, Model: model, RetryAfter: wait, Err: err}
	if m := regainPattern.FindStringSubmatch(body); m != nil {
		out.Regain = m[1] + " " + m[2] + " UTC"
	}
	return out
}

// retryableStatus reports whether an error carries a status worth sending the
// call again for. Server errors that are not one of the three classes stay
// retryable because the SDK's own retries, which did that, are off.
func retryableStatus(err error) bool {
	var ae *anthropic.Error
	var he *httpStatusError
	status := 0
	switch {
	case errors.As(err, &ae):
		status = ae.StatusCode
	case errors.As(err, &he):
		status = he.Status
	}
	return status == http.StatusInternalServerError || status == http.StatusBadGateway ||
		status == http.StatusGatewayTimeout || status == http.StatusRequestTimeout
}

// StatusError is a non-200 answer kept with its status, body and retry-after,
// so ClassifyProviderError can recognise it. Its text is msg. The scout's
// OpenAI wire uses it for the answers it reads itself.
func StatusError(resp *http.Response, body []byte, msg string) error {
	return &httpStatusError{
		Status: resp.StatusCode, Body: string(body),
		RetryAfter: parseRetryAfter(resp.Header), msg: msg,
	}
}
