// Package findings is Redline's wire format. It is not a new schema: it is an
// independent reimplementation of doctor's JSON shape (gorefactor/doctor,
// SchemaVersion 1), extended additively. It reuses doctor's JSON contract
// without sharing any of doctor's code.
package findings

import (
	"sort"
	"strings"

	"github.com/chrisophus/redline/internal/cover"
	"github.com/chrisophus/redline/internal/mutation"
)

// SchemaVersion guards the JSON encoding of Report. Kept in lockstep with
// doctor's constant of the same name.
const SchemaVersion = 1

// Severity of a finding.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
	SeverityInfo    Severity = "info"
)

// Category classifies a finding. Redline adds its own categories rather than
// overloading doctor's: doctor's "api" means undeclared Go exported-API
// changes, which is a different thing from an HTTP contract change.
type Category string

const (
	CategorySchema   Category = "schema"   // migrations, database structure
	CategoryContract Category = "contract" // HTTP/OpenAPI contract
	CategoryCover    Category = "cover"    // diff coverage
	CategoryUI       Category = "ui"       // rendered interface
	CategoryLint     Category = "lint"     // lint delta, suppressions, lint config
	CategoryReview   Category = "review"   // agent review comment
	CategoryTests    Category = "tests"    // test-delta facts from the diff
	// CategoryCorrelation is a finding that connects two facts no single
	// producer could have reached: a migration against a struct field, an
	// API removal against a view that still renders. Correlating across
	// producers is what static analysis structurally cannot do, so it gets
	// its own category rather than arriving as an ordinary review comment.
	CategoryCorrelation Category = "correlation"
)

// DefaultSeverity derives a finding's severity from its category. Redline's
// categories all describe changes that alter a contract with something outside
// the diff, so they default to error; a pane may demote per finding.
func (c Category) DefaultSeverity() Severity {
	switch c {
	case CategorySchema, CategoryContract:
		return SeverityError
	case CategoryCorrelation:
		// A contradiction between two producers is worth more than a
		// remark, and less than a measurement. It never gates: see Verdict.
		return SeverityWarning
	case CategoryReview:
		return SeverityInfo
	case CategoryTests:
		return SeverityInfo
	default:
		return SeverityWarning
	}
}

// Source names where a finding came from. Every pane Redline ships is
// deterministic; the field stays in the wire format so a reader of
// findings.json can see that stated rather than assumed.
type Source string

const (
	SourceDeterministic Source = "deterministic"
	SourceLLM           Source = "llm"
)

// Confidence is how sure a reviewer is of a finding it could not measure.
// It applies to source "llm" only: a pane's finding is an observation, and
// an observation is not more or less confident, it either happened or did
// not.
//
// The field exists so the report can fold the weak ones rather than ask the
// model to censor itself. A model told to report only what it is sure of
// stops reporting the class of finding this whole layer exists to surface.
type Confidence string

const (
	ConfidenceHigh   Confidence = "high"
	ConfidenceMedium Confidence = "medium"
	ConfidenceLow    Confidence = "low"
)

// NormalizeConfidence maps whatever a review file wrote onto the three
// levels, falling back to medium so the fold rule is total. An unknown
// spelling must not sort a finding out of every bucket.
func NormalizeConfidence(c Confidence) Confidence {
	switch Confidence(strings.ToLower(strings.TrimSpace(string(c)))) {
	case ConfidenceHigh, "certain":
		return ConfidenceHigh
	case ConfidenceLow, "speculative", "unsure":
		return ConfidenceLow
	}
	return ConfidenceMedium
}

// Anchor is a pane-relative location, for findings that have no file:line.
// Kind names the pane's identity scheme ("migration", "table.column",
// "method path"); ID is the value. Anchor identity must be stable across runs
// because the fingerprint is the join key for human comment state.
type Anchor struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// Key returns the anchor's contribution to a fingerprint.
func (a *Anchor) Key() string {
	if a == nil {
		return ""
	}
	return a.Kind + ":" + a.ID
}

// Finding is one diagnostic from one pane. Fields through Context mirror
// doctor's Finding; the rest are Redline's additive extension.
type Finding struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line,omitempty"`
	// StartLine is the first line of a ranged comment. Zero means the comment
	// anchors on Line alone. When set it must be less than or equal to Line.
	StartLine int `json:"startLine,omitempty"`
	// Side is the diff side the comment anchors to: "RIGHT" for the new file
	// (the default) or "LEFT" for a removed line on the old file. Empty means
	// RIGHT. A reviewer's comment on a deleted line carries LEFT, and a post
	// that always sent RIGHT put it on the wrong code. Redline's own findings
	// are about the new file and leave this empty.
	Side        string   `json:"side,omitempty"`
	Rule        string   `json:"rule"`
	Substrate   string   `json:"substrate"`
	Category    Category `json:"category"`
	Severity    Severity `json:"severity"`
	Message     string   `json:"message"`
	New         bool     `json:"new"`
	Fingerprint string   `json:"fingerprint"`
	// ID is the printable handle for Fingerprint. It is what a reviewer
	// puts in relatedFindings, because the fingerprint itself is
	// NUL-separated and cannot survive being written down.
	ID     string `json:"id"`
	FixCmd string `json:"fixCmd,omitempty"`
	// Suggestion is a literal single-file replacement for the anchored lines,
	// rendered as a GitHub suggestion block when short enough. Empty means no
	// proposed fix; a suggestion that would need more than one file is refused
	// rather than emitted wrong.
	Suggestion string `json:"suggestion,omitempty"`
	Context    string `json:"context,omitempty"`

	Anchor   *Anchor  `json:"anchor,omitempty"`   // pane-relative location; file:line often absent
	Evidence []string `json:"evidence,omitempty"` // observation IDs backing the claim
	Expected string   `json:"expected,omitempty"` // for surprise ranking
	Observed string   `json:"observed,omitempty"`
	Source   Source   `json:"source,omitempty"`
	// RelatedFindings are the fingerprints of findings this one builds on.
	// It is what makes the contract bidirectional: a producer that consumes
	// the schema it emits can reference a prior finding instead of restating
	// it, and the report renders the connection against both sources rather
	// than duplicating the text.
	RelatedFindings []string `json:"relatedFindings,omitempty"`
	// Question is what the reviewer said would settle this finding, for
	// source "llm" only. It is carried to the pull request in a hidden marker,
	// so a later review can tell that a differently worded comment is the same
	// claim: a fingerprint is file plus wording, and wording is exactly what
	// moves between two runs.
	Question Question `json:"question,omitempty"`
	// Confidence is meaningful for source "llm" only. Empty on a
	// deterministic finding, where it would be a category error.
	Confidence Confidence `json:"confidence,omitempty"`
	// Ruling is the verifying pass's verdict on this finding, for source
	// "llm" only, and empty when no pass ran. It is carried separately from
	// Confidence because the two answer different questions: Confidence is
	// how sure the reviewer was, and this is what the repository said back.
	// Only a kept verdict reaches an author, whatever the severity.
	Ruling string `json:"ruling,omitempty"`
	// Verdict is the agent's judgment of this finding, merged from review.json
	// after fingerprints are stamped. Nil until an agent has ruled on it.
	Verdict *Verdict `json:"verdict,omitempty"`
}

// Verdict is an agent's judgment of a finding, ingested from review.json and
// joined by fingerprint. Redline never fills it: the instrument states facts,
// the agent supplies the reading, so Source is always "llm". Ruling is a short
// controlled word per finding class (justified / should-fix / rule-noisy for a
// suppression); Rationale is one line of why.
type Verdict struct {
	Ruling    string `json:"ruling"`
	Rationale string `json:"rationale,omitempty"`
	// Fix is the agent's recommendation for how to resolve the finding, one or
	// two lines. Empty when the ruling stands on its own.
	Fix    string `json:"fix,omitempty"`
	Source Source `json:"source"`
}

// SubstrateState records whether a pane produced findings this run.
type SubstrateState string

const (
	SubstrateRan     SubstrateState = "ran"
	SubstrateSkipped SubstrateState = "skipped" // the repository has such files; this change touched none
	SubstrateFailed  SubstrateState = "failed"  // started and errored
	// SubstrateNotApplicable is a pane the repository has no files for at all:
	// no migrations, no API spec, no linter configured. It is recorded here so
	// findings.json says the pane exists, and rendered nowhere. A report on a
	// repository with no API should not mention the API; naming an absence
	// the reader already knows about is noise, and worse, it makes the panes
	// that did apply and failed harder to see.
	SubstrateNotApplicable SubstrateState = "not-applicable"
)

// SubstrateStatus is the per-pane availability record. Redline is non-gating,
// so Gating is always false and GateOK does not apply. But the rendering
// obligation is the same: a pane that did not run renders as "did not run".
type SubstrateStatus struct {
	Name   string         `json:"name"`
	State  SubstrateState `json:"state"`
	Detail string         `json:"detail,omitempty"`
	Gating bool           `json:"gating"`
}

// Confirmation is a check that ran and came back clean. Confirmations are part
// of the deliverable rather than noise to suppress: each is a question the
// reviewer no longer has to ask. They never emit findings and are rendered
// collapsed.
type Confirmation struct {
	Substrate string  `json:"substrate"`
	Rule      string  `json:"rule"`
	Message   string  `json:"message"`
	Anchor    *Anchor `json:"anchor,omitempty"`
}

// Unknown records something a pane could not determine, and why. Section 3 of
// the report: a report that silently covers 60% of a change reads exactly like
// one that covers all of it.
type Unknown struct {
	Substrate string `json:"substrate"`
	Message   string `json:"message"`
	Reason    string `json:"reason,omitempty"`
}

// Coverage records how much of the change Redline actually examined. It is
// the answer to the question a reader of an empty report cannot otherwise ask:
// did every check come back clean, or did nothing look? Without it a report
// covering none of a change is indistinguishable from one covering all of it.
type Coverage struct {
	ChangedFiles  int      `json:"changedFiles"`
	ExaminedFiles int      `json:"examinedFiles"`
	Unexamined    []string `json:"unexamined,omitempty"`

	// Generated are paths dropped from the change as machine output before any
	// pane ran. They are listed rather than merely counted: excluding a file a
	// human actually wrote is the one way this feature can hide a real change,
	// and naming every exclusion is what makes that recoverable.
	Generated []string `json:"generated,omitempty"`
	// GeneratedAdded and GeneratedRemoved are the lines those paths moved,
	// so a posted review can say how big the machine output was without
	// listing it.
	GeneratedAdded   int `json:"generatedAdded,omitempty"`
	GeneratedRemoved int `json:"generatedRemoved,omitempty"`

	// CoverableFiles counts the changed files a coverage profile could
	// describe (Go files, until the pane reads other formats). Zero means the
	// coverage number does not apply to this change, and the report leaves
	// coverage out entirely rather than reporting a profile as missing for a
	// change no profile could ever cover.
	CoverableFiles int `json:"coverableFiles"`

	// Diff is the share of added lines a test profile shows executed. Nil when
	// no profile was found, which must render as "nobody knows" rather than as
	// zero per cent. Those are very different claims. Only meaningful when
	// CoverableFiles is non-zero.
	Diff *cover.Result `json:"diffCoverage,omitempty"`
}

// CoverageApplies reports whether the coverage number has anything to say
// about this change: a profile was read, or a changed file could have been
// covered by one. When false, coverage is left off the report.
func (c Coverage) CoverageApplies() bool {
	return c.Diff != nil || c.CoverableFiles > 0
}

// Report is the merged result of one Redline run.
type Report struct {
	SchemaVersion int               `json:"schemaVersion"`
	BaseRef       string            `json:"baseRef"`
	BaseSHA       string            `json:"baseSHA,omitempty"`
	Scope         []string          `json:"scope,omitempty"`
	Findings      []Finding         `json:"findings"`
	Substrates    []SubstrateStatus `json:"substrates"`
	NewCount      map[Severity]int  `json:"newCount"`
	Coverage      Coverage          `json:"coverage"`

	Confirmations []Confirmation `json:"confirmations,omitempty"`
	Unknowns      []Unknown      `json:"unknowns,omitempty"`

	// Tools is the per-tool health of the lint delta: which external linters ran
	// with a comparable base revision, and which degraded to added-line findings.
	// Empty when the lint pane did not run. A reader of findings.json sees tool
	// health here rather than parsing it out of unknowns[].reason.
	Tools []ToolStatus `json:"tools,omitempty"`

	// Agent is the review narrative the agent wrote, read from review.json: an
	// overview of the change and a per-file summary, rendered as the agent's.
	Agent *AgentReview `json:"agent,omitempty"`

	// Mutation is the diff-scoped result of a gomutants report, when one is on
	// disk: of the mutants on the lines this change adds, which a test killed and
	// which lived. A lived mutant is a line a test runs but nothing asserts. Nil
	// when no report was found.
	Mutation *mutation.Result `json:"mutation,omitempty"`

	// Captures lists the routes whose screenshots the caller supplied, with
	// the console errors and failed requests it reported. The pictures are in
	// the session and the HTML report, not here: this is the part a reviewer
	// reads as evidence.
	Captures []Capture `json:"captures,omitempty"`
}

// Capture is one route a caller supplied a screenshot or error list for.
type Capture struct {
	Route          string   `json:"route"`
	Viewport       string   `json:"viewport,omitempty"`
	Before         bool     `json:"before,omitempty"`
	After          bool     `json:"after,omitempty"`
	ConsoleErrors  []string `json:"consoleErrors,omitempty"`
	FailedRequests []string `json:"failedRequests,omitempty"`
}

// ToolStatus is the health of one external tool the lint-delta pane ran. Status
// is "ran" when the tool produced a comparable result at base and head, or
// "degraded" when the base run or baseline failed and the delta fell back to
// findings on added lines. A tool that fails at head fails the whole pane, so it
// never appears here: it shows up as a failed substrate instead.
type ToolStatus struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// AgentReview is the agent's prose layer over a change, ingested from
// review.json. The comments in that file become findings; this holds the parts
// that have no single line to anchor to.
type AgentReview struct {
	Overview string            `json:"overview,omitempty"`
	Files    map[string]string `json:"files,omitempty"`
	// Recap is what changed since the previous review of this change, when
	// the describing call was told which commit that was. Beside the overview
	// rather than replacing it: the overview describes the whole change and a
	// reader arriving for the first time needs it.
	Recap string `json:"recap,omitempty"`
	// RecapSince and RecapFiles are the commit the recap measures from and
	// the paths that moved since it. See findings.Review.
	RecapSince string   `json:"recapSince,omitempty"`
	RecapFiles []string `json:"recapFiles,omitempty"`
	// Note is what the person asking for the review told the reviewer.
	Note string `json:"note,omitempty"`
	// HeldBack is the account of diffs the reviewer was not shown. See
	// findings.Review.
	HeldBack *HeldBack `json:"heldBack,omitempty"`
}

// FailedSubstrates returns panes that applied but did not run. Redline is
// non-gating, so this drives rendering rather than exit status.
func (r *Report) FailedSubstrates() []SubstrateStatus {
	var out []SubstrateStatus
	for _, s := range r.Substrates {
		if s.State == SubstrateFailed {
			out = append(out, s)
		}
	}
	return out
}

// Finalize stamps fingerprints, fills defaults and recomputes NewCount.
// Every Redline pane is diff-based by construction: its findings are relative
// to the base, so New is always true and no baseline build is needed.
func (r *Report) Finalize() {
	r.SchemaVersion = SchemaVersion
	r.NewCount = map[Severity]int{}
	for i := range r.Findings {
		f := &r.Findings[i]
		if f.Severity == "" {
			f.Severity = f.Category.DefaultSeverity()
		}
		if f.Source == "" {
			f.Source = SourceDeterministic
		}
		if f.Source == SourceLLM {
			f.Confidence = NormalizeConfidence(f.Confidence)
		} else {
			// A measurement carries no confidence, and none was checked to
			// produce it. Clearing both here means a review file cannot
			// smuggle either onto a pane's finding.
			f.Confidence = ""
			f.Question = Question{}
		}
		f.New = true
		f.Fingerprint = Fingerprint(*f)
		f.ID = ShortID(f.Fingerprint)
		r.NewCount[f.Severity]++
	}
	if r.Findings == nil {
		r.Findings = []Finding{}
	}
	if r.Substrates == nil {
		r.Substrates = []SubstrateStatus{}
	}
}

// FindRef resolves a reference written in relatedFindings, accepting either
// the printable id or the raw fingerprint. Nil when nothing matches, which is
// how a reviewer referencing a finding this run does not have is rendered:
// the reference is dropped rather than shown as a broken link.
func (r *Report) FindRef(ref string) *Finding {
	if ref == "" {
		return nil
	}
	for i := range r.Findings {
		if r.Findings[i].ID == ref || r.Findings[i].Fingerprint == ref {
			return &r.Findings[i]
		}
	}
	return nil
}

// Sort orders by severity, then substrate, then rule, then location, so
// output is stable across runs. Surprise ranking decides emphasis within
// the report; it never decides inclusion.
func Sort(fs []Finding) {
	rank := map[Severity]int{SeverityError: 0, SeverityWarning: 1, SeverityInfo: 2}
	sort.SliceStable(fs, func(i, j int) bool {
		a, b := fs[i], fs[j]
		if rank[a.Severity] != rank[b.Severity] {
			return rank[a.Severity] < rank[b.Severity]
		}
		if a.Substrate != b.Substrate {
			return a.Substrate < b.Substrate
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.File < b.File
	})
}
