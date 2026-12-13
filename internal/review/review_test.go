package review

import (
	"context"

	"github.com/anthropics/anthropic-sdk-go"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/change"
	"github.com/chrisophus/redline/internal/envelope"
	"github.com/chrisophus/redline/internal/feedback"
	"github.com/chrisophus/redline/internal/findings"
)

func priors() *findings.Report {
	r := &findings.Report{Findings: []findings.Finding{
		{Rule: "migration-add-not-null-no-default", Substrate: "redline/sql",
			File: "m/0002.up.sql", Category: findings.CategorySchema,
			Severity: findings.SeverityWarning,
			Message:  "adds NOT NULL column users.tenant_id with no default",
			Observed: "ADD COLUMN tenant_id uuid NOT NULL"},
		{Rule: "agent-comment", Substrate: "redline/review", File: "a.go", Line: 2,
			Category: findings.CategoryReview, Severity: findings.SeverityInfo,
			Message: "a previous reviewer said this", Source: findings.SourceLLM},
	}}
	r.Finalize()
	return r
}

// The packet carries no finding at all now, not the checks' own and not a
// previous reviewer's. A reviewer reading a list of what the panes already
// caught spends its attention on their ground, and the report carries those
// findings whether or not the model saw them.
func TestTheChecksFindingsDoNotReachThePacket(t *testing.T) {
	got, err := Assemble(Input{Report: priors()}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{
		// A deterministic finding, its id, and the words that introduced the
		// list it used to sit in.
		"adds NOT NULL column users.tenant_id",
		"[" + priors().Findings[0].ID + "]",
		"Findings already established",
		// And a previous reviewer's remark, which was never an established
		// fact and must not arrive as one if the section ever grows back.
		"a previous reviewer said this",
	} {
		if strings.Contains(got.Prompt, gone) {
			t.Errorf("the packet still carries %q", gone)
		}
	}
	// What stays is what the checks say about themselves rather than what they
	// found. priors() records no tool run, and lintSentence says nothing when
	// none did, so the sentence is checked against a report that has one.
	ran := priors()
	ran.Tools = []findings.ToolStatus{{Name: "golangci-lint", Status: "ran"}}
	with, err := Assemble(Input{Report: ran}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(with.Prompt, "Linters ran over this change") {
		t.Error("the reviewer is no longer told which linters ran, so it cannot leave their ground to them")
	}
	if strings.Contains(with.Prompt, "adds NOT NULL column users.tenant_id") {
		t.Error("naming the linters brought their findings back with them")
	}
}

// No report at all is not a clean report. Saying the checks found nothing
// when nothing ran tells the reviewer a surface is covered when it is not.
func TestPromptDistinguishesAMissingReportFromAnEmptyOne(t *testing.T) {
	got, err := Assemble(Input{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Prompt, "found nothing") {
		t.Fatal("an absent report must not be presented as checks that found nothing")
	}
	if !strings.Contains(got.Prompt, "not available") {
		t.Fatalf("the absence must be stated: %q", got.Prompt)
	}
}

func TestPromptNamesProducersThatDidNotRun(t *testing.T) {
	got, err := Assemble(Input{Absent: []string{"gorefactor (context): not on PATH"}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "did not run") || !strings.Contains(got.Prompt, "not a pass") {
		t.Fatal("a missing input must be distinguishable from a clean result")
	}
}

func TestPromptSummarizesGeneratedFilesInsteadOfPastingThem(t *testing.T) {
	rep := &findings.Report{}
	rep.Coverage.Generated = []string{"api.pb.go"}
	got, err := Assemble(Input{Report: rep}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "api.pb.go") {
		t.Fatal("an exclusion the reader cannot see is indistinguishable from a file that never changed")
	}
	if strings.Contains(got.Prompt, "```diff") {
		t.Fatal("generated content must not be pasted in")
	}
}

func TestContextBlockIsBudgetedAndLabelled(t *testing.T) {
	env := &envelope.Envelope{
		SchemaVersion: envelope.SchemaVersion,
		Provider:      envelope.Provider{Name: "prov", Version: "v9", Language: "go"},
		Expansions: []envelope.Expansion{
			{Role: envelope.RoleCaller, Symbol: "Caller", File: "c.go",
				StartLine: 3, EndLine: 4, Content: "callIt()"},
		},
	}
	got, err := Assemble(Input{Envelopes: []*envelope.Envelope{env}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "prov v9") {
		t.Fatal("the reader of a fixture must be able to tell which provider resolved it")
	}
	if !strings.Contains(got.Prompt, "caller") {
		t.Fatal("the model must be told a caller is a caller")
	}
}

func TestAssembleIsDeterministic(t *testing.T) {
	in := Input{Report: priors(), Change: &change.Set{Files: []change.File{
		{Path: "a.go", Status: "modified", Added: 1, Diff: "+x"},
	}}}
	first, _ := Assemble(in, Options{})
	for i := 0; i < 10; i++ {
		got, _ := Assemble(in, Options{})
		if got.Prompt != first.Prompt {
			t.Fatal("the same session must assemble the same prompt; a fixture cannot replay otherwise")
		}
	}
}

// The expected cost cannot exceed the worst case: a model cannot emit more
// than its cap. With --max-tokens below the ledger's measured median, the
// unclamped estimate printed an expected cost above the "at most" figure
// beside it, which the reader has to resolve instead of use.
func TestExpectedCostNeverExceedsTheCeilingCost(t *testing.T) {
	in := Input{Report: priors(), Change: &change.Set{Files: []change.File{
		{Path: "a.go", Status: "modified", Added: 1, Diff: "+x"},
	}}}
	got, err := Assemble(in, Options{
		Model:          "claude-sonnet-5",
		MaxTokens:      1_000,
		ExpectedOutput: 40_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.CostKnown {
		t.Fatal("a priced model must produce a known cost")
	}
	if got.CostUSD > got.CostCeilingUSD {
		t.Errorf("expected cost %v exceeds the worst case %v", got.CostUSD, got.CostCeilingUSD)
	}
}

func TestTripwireRefusesBeforeSpending(t *testing.T) {
	big := strings.Repeat("x ", 400_000)
	in := Input{Change: &change.Set{Files: []change.File{{Path: "a.go", Diff: big}}}}
	_, err := Run(context.Background(), in, Options{MaxCostUSD: 0.01})
	if err == nil {
		t.Fatal("a request estimated above the tripwire must be refused before it is sent")
	}
	if !strings.Contains(err.Error(), "tripwire") {
		t.Fatalf("error should name the tripwire, got %v", err)
	}
}

func TestDryRunCallsNothing(t *testing.T) {
	got, err := Run(context.Background(), Input{Report: &findings.Report{}}, Options{DryRun: true})
	if err != nil {
		t.Fatalf("a dry run must work with no credentials at all: %v", err)
	}
	if got.Prompt == "" {
		t.Fatal("a dry run exists to show exactly what would be sent")
	}
	if got.Usage.InputTokens != 0 {
		t.Fatal("a dry run must not report usage it did not incur")
	}
}

func TestDefaultModelIsTheOneTheCostTargetWasBuiltOn(t *testing.T) {
	got, _ := Assemble(Input{}, Options{})
	if got.Model != DefaultModel {
		t.Fatalf("model = %q", got.Model)
	}
	if _, ok := LookupPricing(got.Model); !ok {
		t.Fatal("the default model must have a rate, or every run prints an unknown cost")
	}
}

func TestCostKeepsTokenTypesApart(t *testing.T) {
	u := Usage{InputTokens: 1_000_000}
	plain, _ := u.Cost("claude-sonnet-5")
	cached, _ := Usage{CacheReadTokens: 1_000_000}.Cost("claude-sonnet-5")
	if cached >= plain {
		t.Fatal("a cache read must not price the same as fresh input, or a caching event reads as a context-size event")
	}
	written, _ := Usage{CacheWriteTokens: 1_000_000}.Cost("claude-sonnet-5")
	if written <= plain {
		t.Fatal("a cache write costs above base input")
	}
}

func TestUnknownModelPricesAsUnknownNotFree(t *testing.T) {
	_, ok := Usage{InputTokens: 100}.Cost("some-other-model")
	if ok {
		t.Fatal("an unknown model must not price at zero")
	}
	if !strings.Contains(FormatCost(0, false), "?") {
		t.Fatal("an unknown cost must render as unknown")
	}
}

func TestMergeKeepsTheJudgmentsAlreadyInTheFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "review.json")
	existing := `{"overview":"old","verdicts":{"fp1":{"ruling":"justified"}},
	"mutationVerdicts":{"a.go:1:X":{"ruling":"needs-test"}}}`
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	fresh := findings.Review{Overview: "new", Comments: []findings.ReviewComment{
		{File: "a.go", Line: 1, Body: "fresh remark"},
	}}
	if err := Merge(path, fresh); err != nil {
		t.Fatal(err)
	}
	got, err := findings.LoadReview(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Overview != "new" || len(got.Comments) != 1 {
		t.Fatal("the prose and comments are replaced by the new review")
	}
	if len(got.Verdicts) != 1 {
		t.Fatal("a verdict a reviewer recorded must survive a re-review; overwriting it discards their work")
	}
	if len(got.MutationVerdicts) != 1 {
		t.Fatal("mutation verdicts must survive too")
	}
}

func TestMergeIntoAFreshFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review.json")
	if err := Merge(path, findings.Review{Overview: "x"}); err != nil {
		t.Fatal(err)
	}
	got, err := findings.LoadReview(path)
	if err != nil || got == nil || got.Overview != "x" {
		t.Fatalf("review = %v, err = %v", got, err)
	}
}

func TestSchemaForcesEveryFieldToBePresent(t *testing.T) {
	s := outputSchema()
	req, _ := s["required"].([]string)
	// The set rather than a count: a field added to the schema and left out
	// of required is the failure this guards, and a count says nothing about
	// which field that is.
	want := map[string]bool{"overview": true, "files": true, "comments": true}
	if len(req) != len(want) {
		t.Fatalf("required = %v, want %v", req, want)
	}
	for _, r := range req {
		if !want[r] {
			t.Errorf("required names %q, which the contract does not define", r)
		}
		delete(want, r)
	}
	for r := range want {
		t.Errorf("%q is in the schema but not required, so the model may omit it", r)
	}
	props := s["properties"].(map[string]any)
	comments := props["comments"].(map[string]any)
	item := comments["items"].(map[string]any)
	if item["additionalProperties"] != false {
		t.Fatal("a comment must not carry fields the contract does not define")
	}
	itemReq := item["required"].([]string)
	var hasConfidence bool
	for _, r := range itemReq {
		if r == "confidence" {
			hasConfidence = true
		}
	}
	if !hasConfidence {
		t.Fatal("the field that carries the fold must be required, or it gets dropped quietly")
	}
}

// The ceiling has to bound the whole request. A ceiling that governed only
// the context block would let a large diff carry the total anywhere, which is
// what happened the first time this was wired to a real provider: 205k input
// tokens against a 120k ceiling.
func TestCeilingBoundsTheWholeRequestNotJustTheContext(t *testing.T) {
	var xs []envelope.Expansion
	for i := 0; i < 200; i++ {
		xs = append(xs, envelope.Expansion{
			Role: envelope.RoleCaller, File: "c.go", StartLine: i,
			Content: strings.Repeat("callIt()\n", 200),
		})
	}
	in := Input{
		Change:    &change.Set{Files: []change.File{{Path: "a.go", Diff: strings.Repeat("+line\n", 2000)}}},
		Envelopes: []*envelope.Envelope{{Expansions: xs}},
	}
	got, err := Assemble(in, Options{Ceiling: 20000})
	if err != nil {
		t.Fatal(err)
	}
	if got.InputEstimate > 20000 {
		t.Fatalf("input estimate %d exceeds the 20000 ceiling; cost per review is not a constant",
			got.InputEstimate)
	}
	if got.Budget.DroppedTotal() == 0 {
		t.Fatal("context should have been trimmed to fit alongside the diff")
	}
}

// A request bigger than the whole ceiling is reported. It is not silently
// trimmed. A review of a diff with the middle cut out is worse than an honest
// refusal. The ceiling here is below the tool catalogue and file list alone,
// so holding the diffs back cannot save it; see heldback_test.go for the
// requests it can.
func TestADiffLargerThanTheCeilingIsReported(t *testing.T) {
	in := Input{
		Change: &change.Set{Files: []change.File{{Path: "a.go", Diff: strings.Repeat("+line\n", 20000)}}},
		Envelopes: []*envelope.Envelope{{Expansions: []envelope.Expansion{
			{Role: envelope.RoleEnclosing, Content: "func F() {}"},
		}}},
	}
	got, err := Assemble(in, Options{Ceiling: 500})
	if err != nil {
		t.Fatal(err)
	}
	if !got.OverCeiling {
		t.Fatal("a change too large for one review must say so")
	}
	if got.ContextRoom != 0 {
		t.Fatalf("no context can fit, got room for %d tokens", got.ContextRoom)
	}
	if len(got.Budget.Kept) != 0 {
		t.Fatal("nothing may be kept when there is no room")
	}
	if !strings.Contains(got.Prompt, "+line") {
		t.Fatal("the diff itself is never dropped; a review without it is not a review")
	}
}

// Reporting it is not enough: an over-ceiling request used to be sent
// anyway, with a stderr warning, so the ceiling bounded nothing. --max-cost
// is raised out of the way here so what fails is the ceiling.
func TestAnOverCeilingRequestIsRefusedRatherThanSent(t *testing.T) {
	in := Input{
		Change: &change.Set{Files: []change.File{{Path: "a.go", Diff: strings.Repeat("+line\n", 20000)}}},
	}
	res, err := Run(context.Background(), in, Options{Ceiling: 500, MaxCostUSD: 100})
	if err == nil {
		t.Fatal("a request larger than the ceiling must be refused, not sent")
	}
	if res == nil || !strings.Contains(err.Error(), "review a smaller range") {
		t.Fatalf("the refusal must be the ceiling's, and must name the way out, got %v", err)
	}
	// A dry run prices the request it cannot afford; that is how the caller
	// finds out what ceiling it would take.
	if _, err := Run(context.Background(), in, Options{Ceiling: 500, MaxCostUSD: 100, DryRun: true}); err != nil {
		t.Fatalf("--dry-run must still print an over-ceiling request: %v", err)
	}
}

// The refusal says what the diff is made of. A small file is sent whole, so
// the diff section can weigh several times the raw diff, and a bare token
// count reads as a miscount.
func TestOverCeilingRefusalNamesWhatTheDiffIsMadeOf(t *testing.T) {
	whole := strings.Repeat("line\n", 400)
	in := Input{
		Change: &change.Set{Files: []change.File{
			{Path: "a.go", Diff: "+x\n", Head: whole},
			{Path: "b.go", Diff: "+x\n", Head: whole},
			{Path: "a_test.go", Diff: "+x\n", Head: whole, Status: "modified"},
		}},
		ShowModifiedTests: true,
	}
	_, err := Run(context.Background(), in, Options{Ceiling: 1000, MaxCostUSD: 100})
	if err == nil {
		t.Fatal("expected a refusal")
	}
	for _, want := range []string{"over 3 file(s)", "1 of them test files", "3 sent whole"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should say %q, got %v", want, err)
		}
	}
	in.ShowModifiedTests = false
	_, err = Run(context.Background(), in, Options{Ceiling: 1000, MaxCostUSD: 100})
	if err == nil || !strings.Contains(err.Error(), "1 test file(s) are held back") {
		t.Errorf("held-back tests should be named, got %v", err)
	}
}

// A provider's fragment is sent on every call, so it is priced like any
// other input. It used to be assembled at call time and counted nowhere,
// which understated both the ceiling check and the cost estimate.
func TestProviderFragmentsArePricedAndSent(t *testing.T) {
	frag := strings.Repeat("Go advice. ", 2000)
	env := &envelope.Envelope{
		Provider:       envelope.Provider{Name: "prov", Language: "go"},
		PromptFragment: frag,
	}
	bare, err := Assemble(Input{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Assemble(Input{Envelopes: []*envelope.Envelope{env}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.System, "Go advice.") {
		t.Fatal("the fragment is part of the system block that is sent")
	}
	want := envelope.EstimateTokens(frag)
	if got.FixedEstimate-bare.FixedEstimate < want {
		t.Fatalf("fixed estimate grew by %d for a %d-token fragment",
			got.FixedEstimate-bare.FixedEstimate, want)
	}
	if got.InputEstimate-bare.InputEstimate < want {
		t.Fatalf("input estimate grew by %d for a %d-token fragment",
			got.InputEstimate-bare.InputEstimate, want)
	}
}

func TestContextFitsWhenThereIsRoom(t *testing.T) {
	in := Input{
		Change: &change.Set{Files: []change.File{{Path: "a.go", Diff: "+one line\n"}}},
		Envelopes: []*envelope.Envelope{{Expansions: []envelope.Expansion{
			{Role: envelope.RoleCaller, File: "c.go", StartLine: 1, EndLine: 1, Content: "callIt()"},
		}}},
	}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got.OverCeiling {
		t.Fatal("a small change is not over the ceiling")
	}
	if len(got.Budget.Kept) != 1 || !strings.Contains(got.Prompt, "callIt()") {
		t.Fatal("context that fits must be sent")
	}
}

// The target is an average across reviews. It is not a cap on each one.
// These pin the arithmetic that claim depends on.
func TestLedgerRecordsAndAverages(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []float64{0.05, 0.10, 0.90, 0.20, 0.25} {
		r := &Result{Model: "claude-sonnet-5", CostUSD: c, CostKnown: true,
			Duration: 2 * 1e9, Usage: Usage{InputTokens: 1000}}
		if err := Record(dir, r); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := ReadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 5 {
		t.Fatalf("entries = %d", len(entries))
	}
	s := Summarize(entries)
	if s.Count != 5 {
		t.Fatalf("count = %d", s.Count)
	}
	if got := s.Mean; got < 0.29 || got > 0.31 {
		t.Fatalf("mean = %.4f, want 0.30", got)
	}
	if s.Median != 0.20 {
		t.Fatalf("median = %.4f, want 0.20", s.Median)
	}
	// The tail has to stay visible beside the average: one expensive review
	// among cheap ones is exactly what a mean alone hides.
	if s.Max != 0.90 {
		t.Fatalf("max = %.4f", s.Max)
	}
	if s.Min != 0.05 {
		t.Fatalf("min = %.4f", s.Min)
	}
}

// SynopsisOutputTokens is zero on a row with no synopsis stage and on one
// whose walkthrough was reused for free; SynopsisReused is the only field
// that tells the two apart, so it has to survive the round trip through the
// ledger file, not just live on the in-memory Result.
func TestLedgerRecordsSynopsisReused(t *testing.T) {
	dir := t.TempDir()
	r := &Result{Model: "claude-sonnet-5", CostUSD: 0.10, CostKnown: true, Synopsis: true, SynopsisReused: true}
	if err := Record(dir, r); err != nil {
		t.Fatal(err)
	}
	entries, err := ReadLedger(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !entries[0].Synopsis || !entries[0].SynopsisReused {
		t.Fatalf("entries = %+v, want one row with synopsis and synopsisReused both true", entries)
	}
}

// The p90 has to represent the tail. It must not equal the maximum. The old
// (n*9)/10 index sat one rank too high, so with ten or fewer reviews p90 was
// always the single most expensive one, and the tail statistic said nothing
// the max did not.
func TestP90IsTheTailAndNotTheMaximum(t *testing.T) {
	var entries []Entry
	for _, c := range []float64{
		0.01, 0.02, 0.03, 0.04, 0.05, 0.06, 0.07, 0.08, 0.09, 0.10,
		0.11, 0.12, 0.13, 0.14, 0.15, 0.16, 0.17, 0.18, 0.19, 2.00,
	} {
		entries = append(entries, Entry{Model: "claude-sonnet-5", CostUSD: c, Known: true})
	}
	s := Summarize(entries)
	if s.P90 != 0.18 {
		t.Fatalf("p90 = %.4f, want 0.18 (the 18th of 20 sorted costs)", s.P90)
	}
	if s.P90 == s.Max {
		t.Fatalf("p90 equals the max at 20 reviews; one outlier is being reported as the tail")
	}
	if s.Median != 0.10 {
		t.Fatalf("median = %.4f, want 0.10", s.Median)
	}
}

// Two reviews: the median must not be the expensive one.
func TestMedianOfTwoIsNotTheLarger(t *testing.T) {
	s := Summarize([]Entry{
		{Model: "claude-sonnet-5", CostUSD: 0.90, Known: true},
		{Model: "claude-sonnet-5", CostUSD: 0.10, Known: true},
	})
	if s.Median != 0.10 {
		t.Fatalf("median = %.4f, want 0.10", s.Median)
	}
}

func TestUnknownRatesAreExcludedNotCountedAsZero(t *testing.T) {
	dir := t.TempDir()
	if err := Record(dir, &Result{Model: "claude-sonnet-5", CostUSD: 0.40, CostKnown: true}); err != nil {
		t.Fatal(err)
	}
	if err := Record(dir, &Result{Model: "mystery", CostKnown: false}); err != nil {
		t.Fatal(err)
	}
	entries, _ := ReadLedger(dir)
	s := Summarize(entries)
	if s.Count != 1 || s.Unknown != 1 {
		t.Fatalf("count/unknown = %d/%d", s.Count, s.Unknown)
	}
	if s.Mean != 0.40 {
		t.Fatalf("mean = %.4f: an unpriced review must not drag the average down as a zero", s.Mean)
	}
	if !strings.Contains(s.String(), "no rate") {
		t.Fatalf("the excluded reviews must be named, got %q", s.String())
	}
}

func TestEmptyLedgerSaysSoRatherThanReportingZero(t *testing.T) {
	entries, err := ReadLedger(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := Summarize(entries).String(); !strings.Contains(got, "no reviews") {
		t.Fatalf("got %q", got)
	}
}

// A small change must be cheap. If the ceiling were also the budget, every
// review would cost the same and the average would be the cap.
func TestASmallChangeCostsFarLessThanTheCeiling(t *testing.T) {
	in := Input{Change: &change.Set{Files: []change.File{
		{Path: "a.go", Status: "modified", Added: 2, Diff: "+two\n+lines\n"},
	}}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got.InputEstimate > 5000 {
		t.Fatalf("a two-line change assembled %d input tokens", got.InputEstimate)
	}
	cost, ok := EstimateCost(got.Model, got.InputEstimate, 4000)
	if !ok || cost > 0.10 {
		t.Fatalf("a two-line change should cost cents, got %s", FormatCost(cost, ok))
	}
}

func TestExploreCatalogueCostsNothingUntilAsked(t *testing.T) {
	kept := []envelope.Expansion{
		{Role: envelope.RoleHistory, Symbol: "Drain", File: "q.go", StartLine: 6, EndLine: 6,
			Content: strings.Repeat("commit log line\n", 400)},
		{Role: envelope.RoleCaller, Symbol: "Drain", File: "c.go", StartLine: 10, EndLine: 12,
			Content: strings.Repeat("callIt()\n", 400)},
	}
	cat := catalogue(kept)
	if strings.Contains(cat, "commit log line") || strings.Contains(cat, "callIt()") {
		t.Fatal("the catalogue must list what is available without sending it")
	}
	for _, want := range []string{"e0", "e1", "history", "caller", "q.go:6-6"} {
		if !strings.Contains(cat, want) {
			t.Errorf("catalogue is missing %q", want)
		}
	}
	if got := envelope.EstimateTokens(cat); got > 200 {
		t.Fatalf("a two-entry catalogue cost %d tokens; it must stay cheap enough to always send", got)
	}
}

func TestFetchReturnsOnlyWhatWasAskedFor(t *testing.T) {
	kept := []envelope.Expansion{
		{Role: envelope.RoleHistory, Symbol: "A", File: "a.go", Content: "history body"},
		{Role: envelope.RoleCaller, Symbol: "B", File: "b.go", Content: "caller body"},
	}
	got := fetch(kept, []string{"e1"})
	if !strings.Contains(got, "caller body") {
		t.Fatal("the requested entry must come back in full")
	}
	if strings.Contains(got, "history body") {
		t.Fatal("fetching one entry must not send the others")
	}
}

func TestFetchIsHonestAboutBadIds(t *testing.T) {
	kept := []envelope.Expansion{{Role: envelope.RoleCaller, Content: "x"}}
	got := fetch(kept, []string{"e9", "nonsense"})
	if !strings.Contains(got, "no such id") {
		t.Fatalf("an id that does not exist must say so rather than return nothing: %q", got)
	}
}

func TestFetchDeduplicatesRepeatedIds(t *testing.T) {
	kept := []envelope.Expansion{{Role: envelope.RoleCaller, Symbol: "A", Content: "body"}}
	got := fetch(kept, []string{"e0", "e0", "e0"})
	if strings.Count(got, "body") != 1 {
		t.Fatal("asking twice must not be charged twice")
	}
}

// In explore mode the cap acts as a governor rather than a tripwire: the
// point of the mode is to spend more, so what stops it has to be the limit
// itself.
func TestExploreCapCountsTheResendThatHasNotHappenedYet(t *testing.T) {
	res := &Result{CostUSD: 0.30, CostKnown: true}
	msg := &anthropic.BetaMessage{}
	msg.Usage.InputTokens = 100_000
	msg.Usage.OutputTokens = 1_000
	// Another turn resends 101k tokens, about 20 cents on Sonnet, which would
	// take 0.30 past a 0.50 cap.
	if !capReached(res, Options{Model: "claude-sonnet-5", MaxCostUSD: 0.50}, msg) {
		t.Fatal("the cap must account for the resend the next turn would pay for")
	}
	if capReached(res, Options{Model: "claude-sonnet-5", MaxCostUSD: 2.00}, msg) {
		t.Fatal("a cap with room left must not stop the loop")
	}
}

func TestExploreCapDoesNotFireOnAnUnpricedModel(t *testing.T) {
	res := &Result{CostUSD: 0, CostKnown: false}
	msg := &anthropic.BetaMessage{}
	if capReached(res, Options{Model: "mystery", MaxCostUSD: 0.01}, msg) {
		t.Fatal("a model with no rate cannot be governed by a dollar cap; do not pretend otherwise")
	}
}

func TestModeDefaultsToOneShot(t *testing.T) {
	if got := (Options{}).withDefaults(); got.Mode != ModeOneShot {
		t.Fatalf("mode = %q; explore costs more and must be asked for", got.Mode)
	}
}

// Test code is measured rather than read. The reviewer is told the tests
// moved and how much, and the bodies stay out of the request.
func TestPromptNamesTestFilesInsteadOfSendingThem(t *testing.T) {
	in := Input{Change: &change.Set{Files: []change.File{
		{Path: "store.go", Status: "modified", Added: 3, Diff: "@@ -1,1 +1,3 @@\n+ok := insert()",
			Head: "package store\n\nfunc insert() bool { return true }\n", Language: "go"},
		{Path: "store_test.go", Status: "modified", Added: 40, Removed: 2,
			Diff: "@@ -1,1 +1,40 @@\n+func TestInsert(t *testing.T) { mustNotAppear() }",
			Head: "package store\n\nfunc TestInsert(t *testing.T) { mustNotAppear() }\n", Language: "go"},
	}}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Prompt, "mustNotAppear") {
		t.Fatal("test bodies must not reach the request")
	}
	if !strings.Contains(got.Prompt, "store_test.go") {
		t.Fatal("an exclusion the reader cannot see reads as a change with no tests")
	}
	if !strings.Contains(got.Prompt, "+40 -2") {
		t.Fatal("how much moved in the tests is the part that survives the exclusion")
	}
	if !strings.Contains(got.Prompt, "### store.go") {
		t.Fatal("the code under test still has to be sent")
	}
}

// With ShowModifiedTests, an existing test that was edited is sent, because
// that is where a test rewritten to fit new behavior shows up. New and deleted
// test files are still only named.
func TestShowModifiedTestsSendsExistingTestDiffs(t *testing.T) {
	in := Input{ShowModifiedTests: true, Change: &change.Set{Files: []change.File{
		{Path: "store.go", Status: "modified", Added: 1, Diff: "@@ -1,1 +1,1 @@\n+x", Language: "go"},
		{Path: "store_test.go", Status: "modified", Added: 1, Removed: 1,
			Diff: "@@ -1,1 +1,1 @@\n-want := 3\n+want := 4", Language: "go"},
		{Path: "old_test.go", Status: "deleted", Removed: 2,
			Diff: "@@ -1,2 +0,0 @@\n-func TestGone(t *testing.T) { removedAssertion() }", Language: "go"},
		{Path: "new_test.go", Status: "added", Added: 5,
			Diff: "@@ -0,0 +1,5 @@\n+func TestNew(t *testing.T) { newBody() }", Language: "go"},
	}}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "+want := 4") {
		t.Fatal("modified tests must be sent when asked for")
	}
	if strings.Contains(got.Prompt, "newBody") || strings.Contains(got.Prompt, "removedAssertion") {
		t.Fatal("new and deleted test files stay held back")
	}
	if !strings.Contains(got.Prompt, "2 test file(s) also changed (+5 -2) and are not shown: old_test.go, new_test.go") {
		t.Fatal("the held-back line must name only what was held back")
	}
	if !strings.Contains(got.Prompt, "were modified and are shown: store_test.go.") {
		t.Fatal("the review must be told why these tests are shown")
	}
	shown := in.ShownFiles()
	if !shown["store_test.go"] || shown["old_test.go"] || shown["new_test.go"] {
		t.Fatalf("shown files = %v", shown)
	}
}

// A change that is only tests has nothing else to review, so the tests are
// the change and they are sent.
func TestATestOnlyChangeIsStillReviewed(t *testing.T) {
	in := Input{Change: &change.Set{Files: []change.File{
		{Path: "store_test.go", Status: "modified", Added: 4,
			Diff: "@@ -1,1 +1,4 @@\n+func TestInsert(t *testing.T) { assertThis() }", Language: "go"},
	}}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "assertThis") {
		t.Fatal("a review shown none of the change is not a review")
	}
}

// The context block obeys the same rule the diff does: a provider resolves a
// test that covers a changed symbol, and Redline decides not to pay for it.
func TestTestExpansionsAreHeldBackAndCounted(t *testing.T) {
	env := &envelope.Envelope{
		SchemaVersion: envelope.SchemaVersion,
		Provider:      envelope.Provider{Name: "prov", Version: "v9", Language: "go"},
		Expansions: []envelope.Expansion{
			{Role: envelope.RoleTest, Symbol: "TestInsert", File: "store_test.go",
				StartLine: 1, EndLine: 3, Content: "func TestInsert() { coveringTest() }"},
			{Role: envelope.RoleEnclosing, Symbol: "helper", File: "helper_test.go",
				StartLine: 1, EndLine: 3, Content: "func helper() { fixtureBody() }"},
			{Role: envelope.RoleCaller, Symbol: "Caller", File: "c.go",
				StartLine: 3, EndLine: 4, Content: "callIt()"},
		},
	}
	in := Input{
		Change: &change.Set{Files: []change.File{
			{Path: "store.go", Status: "modified", Added: 1, Diff: "@@ -1,1 +1,1 @@\n+x", Language: "go"},
		}},
		Envelopes: []*envelope.Envelope{env},
	}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Prompt, "coveringTest") || strings.Contains(got.Prompt, "fixtureBody") {
		t.Fatal("a test expansion is test code, whatever role it arrived under")
	}
	if !strings.Contains(got.Prompt, "callIt()") {
		t.Fatal("the rest of the context still has to be spent")
	}
	if got.Budget.Excluded != 2 {
		t.Fatalf("Excluded = %d, want 2; a silent exclusion cannot be measured", got.Budget.Excluded)
	}
	if !strings.Contains(got.Budget.Summary(), "test code") {
		t.Fatalf("the summary must say what was withheld: %q", got.Budget.Summary())
	}
}

// Two runs of one review on one pull request posted the same defect twice in
// different words, and no fingerprint could have caught it, because a
// reviewer's fingerprint is its wording. The only thing that can is telling
// the next review what the last one said.
func TestPromptSaysWhatThisPullRequestAlreadyHeard(t *testing.T) {
	in := Input{Prior: []feedback.Thread{{
		Fingerprint: "internal/feed/offer.go\x00agent-comment\x00races",
		File:        "internal/feed/offer.go", Line: 42,
		Said:     "StageObject checks for already staged before starting the transaction.",
		Resolved: true,
		Replies: []feedback.Reply{{
			Author: "chrisophus",
			Body:   "Not fixing. Same pre-transaction idempotency check as account feed staging.",
		}},
	}}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "Already said on this pull request") {
		t.Fatalf("the section is missing:\n%s", got.Prompt)
	}
	if !strings.Contains(got.Prompt, "internal/feed/offer.go:42") {
		t.Fatal("a thread without its location cannot be matched to a finding")
	}
	if !strings.Contains(got.Prompt, "account feed staging") {
		t.Fatal("the reply is the convention nobody wrote down; it has to reach the model")
	}
	if !strings.Contains(got.Prompt, "chrisophus replied") {
		t.Fatal("a reply presented without its author reads as a fact rather than a position")
	}
}

// A resolved thread with no reply means "fixed" and "dismissed with a click"
// equally. Reporting it as either would be inventing a fact.
func TestASilentlyResolvedThreadIsReportedAsAmbiguous(t *testing.T) {
	in := Input{Prior: []feedback.Thread{
		{File: "a.go", Line: 1, Said: "x", Resolved: true},
		{File: "b.go", Line: 2, Said: "y", Down: 2},
	}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Prompt, "may mean fixed or may mean dismissed") {
		t.Fatalf("a click is not an answer and must not read as one:\n%s", got.Prompt)
	}
	if !strings.Contains(got.Prompt, "2 marked it wrong") {
		t.Fatal("the one unambiguous signal on the list did not reach the model")
	}
}

// Every target but a pull request has nowhere for a conversation to have
// happened, so the section is absent rather than empty. A heading with nothing
// under it tells a reader something false.
func TestNoPriorConversationRendersNoSection(t *testing.T) {
	got, err := Assemble(Input{Report: priors()}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Prompt, "Already said on this pull request") {
		t.Fatal("a working-tree review has no pull request to have heard anything")
	}
}

// What is priced has to be what is sent. The section is part of the fixed
// half, so an estimate that left it out would admit a request larger than the
// ceiling it was admitted under.
func TestThePriorConversationIsPriced(t *testing.T) {
	long := strings.Repeat("the author explained at length why this is deliberate. ", 200)
	with, err := Assemble(Input{Prior: []feedback.Thread{{
		File: "a.go", Line: 1, Said: "x",
		Replies: []feedback.Reply{{Author: "someone", Body: long}},
	}}}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	without, err := Assemble(Input{}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if with.FixedEstimate <= without.FixedEstimate {
		t.Fatalf("the conversation costs tokens and was priced at zero: %d vs %d",
			with.FixedEstimate, without.FixedEstimate)
	}
}

// The tripwire prices what the run will actually send. A verified run sends
// the ruling too, and the ledger measured verified runs recording 1.5x to 1.8x
// the input their estimate had been checked against, so a guard that prices
// stage one alone waves through a run it was asked to stop.
func TestTheTripwirePricesTheCheckingPassItIsAboutToRun(t *testing.T) {
	in := smallInput()
	opts := Options{Model: "claude-sonnet-5", MaxTokens: 8000}
	one, err := Assemble(in, opts.withDefaults())
	if err != nil {
		t.Fatal(err)
	}
	if !one.CostKnown {
		t.Fatal("the test model is unpriced, so this proves nothing")
	}
	extra := verifyCeilingCost(Options{Verify: true, Model: opts.Model}.withDefaults(), one)
	if extra <= 0 {
		t.Fatal("the checking pass was priced at nothing")
	}
	if got := verifyCeilingCost(opts.withDefaults(), one); got != 0 {
		t.Errorf("a run that will not check anything was charged %v for it", got)
	}

	// A cap set high enough to cover stage one but too low for the pass that
	// follows it.
	opts.MaxCostUSD = one.CostCeilingUSD + extra/2
	opts.Verify = true
	if _, err := Run(context.Background(), in, opts); err == nil ||
		!strings.Contains(err.Error(), "tripwire") {
		t.Fatalf("a run whose two calls are over the cap was allowed: %v", err)
	}
}

// A brief review's reply is not grammar-constrained, so the object arrives
// however the model felt like framing it. Each shape here came back from a
// real call during the sweep that measured this mode.
func TestBriefReplyNarrowsToTheObject(t *testing.T) {
	const want = `{"overview":"a","comments":[]}`
	for name, reply := range map[string]string{
		"bare":            want,
		"fenced":          "```json\n" + want + "\n```",
		"preamble":        "Looking at this diff carefully:\n\n" + want,
		"fenced preamble": "I checked the resolve path.\n\n```json\n" + want + "\n```\n\nThat is all.",
		"trailing prose":  want + "\n\nLet me know if you want more detail.",
	} {
		if got := jsonObjectOf(reply); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
	// All prose is a broken contract, and the parser's error is worth more to
	// whoever reads it than an empty body would be.
	const prose = "## Overview\n\nThis change adds a pane."
	if got := jsonObjectOf(prose); got != prose {
		t.Errorf("a reply with no object was rewritten to %q", got)
	}
}

// Every stage gets the same harness half. The short prompt this used to pick
// between is gone, and with it the stage test that kept it off the ruling,
// the synopsis, and the cohort partition, each defined by a tool contract it
// did not describe.
func TestEveryStageGetsTheShippedPrompt(t *testing.T) {
	for _, stage := range []string{StageReview, StageRuling, StageSynopsis, StageFindings} {
		if got := systemFor(Options{}, stage); got != systemPrompt {
			t.Errorf("stage %s did not get the shipped prompt", stage)
		}
	}
}

// A thread read over REST has no resolved state, so the prompt must say that
// once rather than let "not closed" read as "still open".
func TestPromptSaysWhenResolutionIsUnknown(t *testing.T) {
	in := Input{Prior: []feedback.Thread{
		{File: "a.go", Line: 1, Said: "x", ResolvedUnknown: true},
		{File: "b.go", Line: 2, Said: "y", ResolvedUnknown: true, Replies: []feedback.Reply{{Author: "dev", Body: "ok"}}},
	}}
	got, err := Assemble(in, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got.Prompt, "Whether a thread was resolved is not known"); n != 1 {
		t.Fatalf("want the note once, got %d:\n%s", n, got.Prompt)
	}
	if strings.Contains(got.Prompt, "thread still open") || strings.Contains(got.Prompt, "nobody closed it") {
		t.Fatalf("an unknown state was reported as open:\n%s", got.Prompt)
	}
}
