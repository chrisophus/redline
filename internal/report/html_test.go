package report

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/change"
	"github.com/chrisophus/redline/internal/cover"
	"github.com/chrisophus/redline/internal/findings"
	"github.com/chrisophus/redline/internal/mutation"
	"github.com/chrisophus/redline/internal/pane"
	"github.com/chrisophus/redline/internal/screenshots"
	"github.com/chrisophus/redline/internal/target"
)

func TestHighlightDiffForUsesSourceLineNumbers(t *testing.T) {
	diff := "diff --git a/foo.go b/foo.go\n" +
		"--- a/foo.go\n" +
		"+++ b/foo.go\n" +
		"@@ -10,3 +10,4 @@ func x() {\n" +
		" context\n" +
		"-old\n" +
		"+new\n" +
		" more\n"
	got := highlightDiffFor("foo.go", diff, nil)
	if !strings.Contains(got, `data-file="foo.go" data-line="11" data-side="new">+new</span>`) {
		t.Fatalf("added line should be new-file line 11, got:\n%s", got)
	}
	if !strings.Contains(got, `data-file="foo.go" data-line="11" data-side="old">-old</span>`) {
		t.Fatalf("deleted line should be old-file line 11, got:\n%s", got)
	}
	if !strings.Contains(got, `data-line="10" data-side="new"> context</span>`) {
		t.Fatalf("context line should be new-file line 10, got:\n%s", got)
	}
	if strings.Contains(got, `data-line="7"`) || strings.Contains(got, `data-line="8"`) {
		t.Fatalf("must not use dump-row indexes:\n%s", got)
	}
}

// The HTML report dropped pane.Render (the lint delta's "N introduced, M
// resolved", a suppression's added-directive list) on the floor entirely.
// Markdown has rendered it since section1 existed. A report with a real
// lint delta and nothing under a "Lint" heading anywhere on the page is
// this bug; this is the regression test for it.
func TestWhatChangedSectionRendersPaneSummaries(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report:  &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change:  &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}},
		Renders: []pane.Render{{Title: "Lint delta", Summary: "3 finding(s) introduced, 9 resolved (golangci-lint)"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<h2 id="changed">What changed</h2>`) {
		t.Fatal("a change with pane renders must carry a What changed heading")
	}
	if !strings.Contains(html, "Lint delta") || !strings.Contains(html, "9 resolved") {
		t.Errorf("the pane's own render must appear on the page:\n%s", html)
	}
}

func TestDrillGroupsByLanguageAndKind(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 2}},
		Change: &change.Set{Files: []change.File{
			{Path: "internal/change/change.go", Language: "go", Added: 20, Removed: 3, Diff: "@@ -1 +1 @@\n+x\n"},
			{Path: "internal/change/change_test.go", Language: "go", Added: 80, Removed: 0, Diff: "@@ -1 +1 @@\n+func TestX\n"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<h2 id="drill">Drill in</h2>`) {
		t.Fatal("a change with files must carry the drill-in list")
	}
	// The composition breakdown is now the drill grouping: one group per
	// language and kind, folded in so there is one place to browse files.
	if !strings.Contains(html, "go source") || !strings.Contains(html, "go test") {
		t.Errorf("drill must group by language and kind:\n%s", html)
	}
	for _, p := range []string{"internal/change/change.go", "internal/change/change_test.go"} {
		if !strings.Contains(html, `data-jump="`+p+`"`) {
			t.Errorf("every changed file must be a drill row; missing %q", p)
		}
	}
}

// A finding with a file offers a View code control that opens that file's diff
// in the drawer at the finding's line: the one source view, shared with the
// drill-in, rather than a second inline snippet.
func TestFindingLinksToItsFileInTheDrawer(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Findings: []findings.Finding{
				{File: "a.go", Line: 4, Rule: "lint/errcheck", Message: "unchecked error", Severity: findings.SeverityWarning},
			},
		},
		Change: &change.Set{
			Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1,4 +1,4 @@\n+x := risky()\n"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `class="f-view" data-file="a.go" data-line="4"`) {
		t.Fatal("a finding with a file must offer a View code control targeting its line")
	}
	// The file's diff lives in the store the drawer opens, not in a second
	// inline snippet on the finding.
	if !strings.Contains(html, `data-path="a.go"`) {
		t.Error("the finding's file must be openable in the drawer")
	}
	if strings.Contains(html, "offending code") {
		t.Error("the inline snippet is gone; the drawer is the single source view")
	}
}

func TestDrawerShowsTheFileWalkthroughBesideItsDiff(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Agent:    &findings.AgentReview{Files: map[string]string{"a.go": "moves retry handling into the client"}},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1 @@\n-old\n+new\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := strings.Index(html, `<div id="filestore" hidden>`)
	if store < 0 {
		t.Fatal("the drawer's file store is missing")
	}
	fileStore := html[store:]
	note := strings.Index(fileStore, `class="walkthrough-note"`)
	diff := strings.Index(fileStore, `<pre class="diff">`)
	if note < 0 || diff < 0 || note > diff {
		t.Fatalf("the walkthrough summary must travel with the diff and appear before it:\n%s", fileStore)
	}
	if !strings.Contains(fileStore[:diff], "moves retry handling into the client") {
		t.Fatal("the drawer's file entry must include the walkthrough summary")
	}
}

func TestHTMLIdentityAttribute(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{BaseSHA: "abcdef0123456789", Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{
			Target: &target.Target{Kind: target.KindBranch, Head: "ffffffffffffffff"},
			Files:  []change.File{{Path: "a.go", Diff: "@@ -1 +1 @@\n-a\n+b\n", Areas: []string{"code"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `data-review="abcdef01:ffffffff"`) {
		t.Fatalf("expected identity in body, got a prefix of:\n%s", html[:400])
	}
}

func TestHTMLFileWalkListsEveryChangedFile(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 0}},
		Change: &change.Set{
			Files: []change.File{
				{Path: "cmd/redline/main.go", Status: "modified", Added: 10, Removed: 2, Areas: []string{"code"}},
				{Path: "README.md", Status: "modified", Added: 3, Removed: 1, Areas: []string{"code"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<h2 id="drill">Drill in</h2>`) {
		t.Fatal("report must carry a file list")
	}
	for _, want := range []string{"cmd/redline/main.go", "README.md"} {
		if !strings.Contains(html, want) {
			t.Fatalf("every changed file must appear in the walk; missing %q", want)
		}
	}
}

// A --pr run knows its pull request; the subtitle carries it.
func TestPullRequestRendersFromTheTarget(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{
			Target: &target.Target{Kind: target.KindPR, PR: &target.PullRequest{
				Number: 42, Title: "Add the briefing", URL: "https://example.test/pr/42",
			}},
			Files: []change.File{{Path: "a.go", Areas: []string{"code"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "https://example.test/pr/42") {
		t.Error("the PR the target names must appear on the page")
	}
}

// The sidebar and the page must agree. A section that gains or loses a heading
// without its nav entry moving too leaves a dead link or an unreachable section,
// and neither is visible from reading either file alone.
func TestNavMatchesTheSectionsOnThePage(t *testing.T) {
	full := HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 1,
				Diff: &cover.Result{Profile: "coverage.out", Lines: 4, Covered: 2, Percent: 50}},
			Findings: []findings.Finding{
				{File: "b.sql", Rule: "obs", Message: "observed", Severity: findings.SeverityError},
			},
			Confirmations: []findings.Confirmation{{Rule: "r", Message: "held"}},
			Unknowns:      []findings.Unknown{{Substrate: "s", Message: "unknown"}},
		},
		Change: &change.Set{
			UITouched: true,
			Files:     []change.File{{Path: "a.go", Areas: []string{"code"}, Diff: "@@ -1 +1 @@\n+x\n"}},
		},
	}
	// The pre-push minimum: no findings, no captures, no profile.
	bare := HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 0}},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}},
	}

	navHref := regexp.MustCompile(`data-nav="([^"]+)"`)
	headID := regexp.MustCompile(`<h2 id="([^"]+)"`)

	for name, in := range map[string]HTMLInput{"full": full, "bare": bare} {
		html, err := HTML(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var nav, heads []string
		for _, m := range navHref.FindAllStringSubmatch(html, -1) {
			nav = append(nav, m[1])
		}
		for _, m := range headID.FindAllStringSubmatch(html, -1) {
			heads = append(heads, m[1])
		}
		if len(nav) == 0 {
			t.Fatalf("%s: no sidebar rendered", name)
		}
		if strings.Join(nav, ",") != strings.Join(heads, ",") {
			t.Errorf("%s: sidebar and sections disagree\n nav: %v\nheads: %v", name, nav, heads)
		}
	}
}

// The sidebar should show where the gaps are without scrolling to find them.
func TestNavMarksSectionsThatAreGaps(t *testing.T) {
	html, err := HTML(HTMLInput{
		// UI moved with nothing captured, and a coverable file with no profile.
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 0, CoverableFiles: 1},
			Unknowns: []findings.Unknown{{Substrate: "s", Message: "u"}},
		},
		Change: &change.Set{
			UITouched: true,
			Files:     []change.File{{Path: "web/src/App.tsx", Areas: []string{"ui"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"interface", "coverage", "unknowns"} {
		re := regexp.MustCompile(`data-nav="` + id + `"[^>]*class="gap"`)
		if !re.MatchString(html) {
			t.Errorf("%s should be marked as a gap in the sidebar", id)
		}
	}
	// A section with a real result is not a gap.
	if regexp.MustCompile(`data-nav="drill"[^>]*class="gap"`).MatchString(html) {
		t.Error("the drill-in file list is not a gap")
	}
}

func TestNavIsSelfContainedAndSticky(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<nav class="nav" aria-label="Sections">`) {
		t.Error("the sidebar should be a labelled nav landmark")
	}
	if !strings.Contains(html, ".nav{position:sticky") {
		t.Error("the sidebar must stay put while the page scrolls — that is the whole point")
	}
	// Rendered server-side: the map must exist before any script runs.
	navAt := strings.Index(html, `data-nav=`)
	scriptAt := strings.Index(html, "<script>")
	if navAt < 0 || navAt > scriptAt {
		t.Error("the sidebar must be in the markup, not built by script")
	}
}

// Comments are written against one tree. A payload that does not name it can be
// applied to code the reviewer never saw.
func TestCommentPayloadNamesTheChangeItBelongsTo(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{BaseSHA: "abcdef0123456789", Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{
			Target: &target.Target{Kind: target.KindBranch, Head: "ffffffffffffffff", Label: "feat/x"},
			Files:  []change.File{{Path: "a.go", Diff: "@@ -1 +1 @@\n-a\n+b\n", Areas: []string{"code"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `data-target=`) {
		t.Error("the page must carry the target so the copied payload can name it")
	}
	if !strings.Contains(html, "redlineReviewComments") {
		t.Error("the payload needs a key an agent can recognise")
	}
	for _, want := range []string{"instruction:", "review:", "target:", "comments:"} {
		if !strings.Contains(html, want) {
			t.Errorf("payload missing %q", want)
		}
	}
	if !strings.Contains(html, "make the change") {
		t.Error("the payload should tell the agent what to do with it")
	}
}

// UI capture is not built. Its absence is stated in proportion to whether the
// interface actually moved.
func TestInterfaceSectionIsHonestWhenEmpty(t *testing.T) {
	uiChange := &change.Set{
		UITouched: true,
		Files:     []change.File{{Path: "web/src/App.tsx", Areas: []string{"ui"}}},
	}
	rep := &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 0}}

	html, err := HTML(HTMLInput{Report: rep, Change: uiChange})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "touches the interface and no routes were captured") {
		t.Error("a UI change with no captures must read as a gap")
	}
	// Loud, not a footnote.
	if !strings.Contains(html, `<div class="banner">This change touches the interface`) {
		t.Error("that gap belongs in a banner, not italic small print")
	}

	noUI := &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}}
	html, err = HTML(HTMLInput{Report: rep, Change: noUI})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "touches the interface and no routes were captured") {
		t.Error("a change with no UI files must not claim a UI gap")
	}
	if strings.Contains(html, `id="interface"`) {
		t.Error("a change with no UI files gets no interface section: there is nothing to say")
	}
}

// A report on a repository with no Go code, no API, and no migrations says
// nothing about coverage, the API, or migrations. Naming those absences tells
// the reader nothing they did not know and buries the panes that did apply
// and could not run.
func TestWhatDoesNotApplyIsNotMentioned(t *testing.T) {
	rep := &findings.Report{
		Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
		Substrates: []findings.SubstrateStatus{
			{Name: "migrations", State: findings.SubstrateNotApplicable, Detail: "the repository has no files this pane reads"},
			{Name: "openapi", State: findings.SubstrateNotApplicable, Detail: "the repository has no files this pane reads"},
			{Name: "lint", State: findings.SubstrateSkipped, Detail: "this change touches none of the files this pane reads"},
		},
	}
	ch := &change.Set{Files: []change.File{{Path: "README.md", Areas: []string{"docs"}}}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{
		`id="coverage"`, "No coverage profile was found", "diff covered",
		`id="interface"`,
		"<code>migrations</code>", "<code>openapi</code>",
	} {
		if strings.Contains(html, absent) {
			t.Errorf("page must not mention %q for a change it does not apply to", absent)
		}
	}
	// The pane the repository does have, that this change did not reach, is
	// still listed, folded away.
	if !strings.Contains(html, "1 pane did not apply") || !strings.Contains(html, "<code>lint</code>") {
		t.Error("a pane the repository has but the change did not touch is still listed")
	}

	md := Markdown(rep, nil, nil, ch)
	for _, absent := range []string{"## Coverage", "No coverage profile", "`migrations`", "`openapi`"} {
		if strings.Contains(md, absent) {
			t.Errorf("markdown must not mention %q", absent)
		}
	}
	if !strings.Contains(md, "1 pane(s) did not apply to this change") || !strings.Contains(md, "`lint`") {
		t.Error("markdown still lists the pane the change did not touch")
	}
}

func TestTestFilesAreBrowsableInTheDrill(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 1}},
		Change: &change.Set{Files: []change.File{
			{Path: "internal/run/run.go", Language: "go", Diff: "@@ -1 +1 @@\n-a\n+b\n"},
			{Path: "internal/run/run_test.go", Language: "go", Diff: "@@ -1 +1 @@\n-func TestOld\n+func TestNew\n"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Tests are their own language/kind group now, browsable like any file.
	if !strings.Contains(html, "go test") {
		t.Error("changed tests must appear in their own group")
	}
	if !strings.Contains(html, `data-jump="internal/run/run_test.go"`) {
		t.Error("the test file must be a drill row")
	}
	// Syntax colouring wraps tokens in spans, so compare the text.
	if !strings.Contains(regexp.MustCompile(`<[^>]+>`).ReplaceAllString(html, ""), "func TestNew") {
		t.Error("the test diff must be viewable in the drawer store")
	}
}

// The number stands in for reading the tests, so its absence has to be as
// legible as its presence. A missing profile rendering as 0% would read as
// "nothing is tested", which is a much stronger claim than "nobody measured".
func TestMissingCoverageProfileReadsAsUnknownNotZero(t *testing.T) {
	rep := &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1, CoverableFiles: 1}}
	ch := &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "No coverage profile was found") {
		t.Error("the page must say the number is unknown")
	}
	if !strings.Contains(html, "not the same as untested") {
		t.Error("the page must distinguish unmeasured from untested")
	}
	if strings.Contains(html, "% of the") {
		t.Error("a missing profile must never render as a percentage")
	}
	// The tile reads as unanswered rather than as a score.
	if !strings.Contains(html, `<div class="n warning">?</div><div class="l">diff covered</div>`) {
		t.Error("the coverage tile must show ? when nothing measured it")
	}

	md := Markdown(rep, nil, nil, ch)
	if !strings.Contains(md, "No coverage profile was found") {
		t.Error("markdown must say the same")
	}
}

func TestCoverageNumberNamesItsProfileAndGaps(t *testing.T) {
	rep := &findings.Report{
		Coverage: findings.Coverage{
			ChangedFiles: 1, ExaminedFiles: 1,
			Diff: &cover.Result{
				Profile: "coverage.out", Lines: 10, Covered: 7, Percent: 70,
				Uncovered: []cover.FileGap{{Path: "internal/run/run.go", Lines: []int{12, 13, 14}}},
			},
		},
	}
	ch := &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"70%", "coverage.out", "internal/run/run.go", "7 covered, 3 not"} {
		if !strings.Contains(html, want) {
			t.Errorf("coverage section missing %q", want)
		}
	}

	md := Markdown(rep, nil, nil, ch)
	for _, want := range []string{"70%", "coverage.out", "internal/run/run.go"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown coverage missing %q", want)
		}
	}
}

func TestStaleCoverageProfileIsCalledOut(t *testing.T) {
	rep := &findings.Report{
		Coverage: findings.Coverage{
			ChangedFiles: 1, ExaminedFiles: 1,
			Diff: &cover.Result{Profile: "coverage.out", Lines: 4, Covered: 4, Percent: 100, Stale: true},
		},
	}
	ch := &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}
	// 100% from a profile that predates the change is the most misleading
	// number on the page, so it gets a banner rather than a footnote.
	if !strings.Contains(html, `class="banner">The profile`) {
		t.Error("a stale profile needs a banner beside its number")
	}
	if !strings.Contains(Markdown(rep, nil, nil, ch), "predates this change") {
		t.Error("markdown must flag the stale profile too")
	}
}

func TestGeneratedExclusionsAreNamedOnBothReports(t *testing.T) {
	rep := &findings.Report{
		Coverage: findings.Coverage{
			ChangedFiles: 1, ExaminedFiles: 1,
			Generated: []string{"internal/api/oas_schemas_gen.go", "go.sum"},
		},
	}
	ch := &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2 generated files excluded", "oas_schemas_gen.go", "go.sum"} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML must name every exclusion; missing %q", want)
		}
	}

	md := Markdown(rep, nil, nil, ch)
	for _, want := range []string{"2 generated file(s) excluded", "oas_schemas_gen.go", "go.sum"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown must name every exclusion; missing %q", want)
		}
	}
}

// The tiles block once closed .wrap early, so every section below it rendered
// outside the page's max-width and padding.
func TestPageWrapperClosesOnce(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "\n/div>") {
		t.Error("stray /div> renders as literal text on the page")
	}
	if opens, closes := strings.Count(html, "<div"), strings.Count(html, "</div>"); opens != closes {
		t.Errorf("unbalanced divs: %d opened, %d closed", opens, closes)
	}
}

func TestMarkdownFileSection(t *testing.T) {
	md := Markdown(&findings.Report{Coverage: findings.Coverage{ChangedFiles: 1}}, nil, nil,
		&change.Set{Files: []change.File{{Path: "a.go", Status: "added", Added: 4}}})
	if !strings.Contains(md, "## Files") || !strings.Contains(md, "`a.go`") {
		t.Fatalf("expected file walkthrough, got:\n%s", md)
	}
}

func TestMarkdownSection3DoesNotClaimCompleteCoverage(t *testing.T) {
	rep := findings.Report{
		Coverage: findings.Coverage{
			ChangedFiles:  2,
			ExaminedFiles: 1,
			Unexamined:    []string{"README.md"},
		},
	}
	md := Markdown(&rep, nil, nil, nil)
	if strings.Contains(md, "Nothing. Every check that applies") {
		t.Fatal("section 3 must not claim every check ran when files are unexamined")
	}
	if !strings.Contains(md, "were not in any pane's scope") {
		t.Fatalf("expected an unexamined-files sentence, got:\n%s", md)
	}
}

// A deleted line whose text begins with "--" is content, not a file header.
// Misreading it left the old-side cursor behind and shifted every following
// line number in the hunk. That is the exact failure line anchoring exists to avoid.
func TestDiffLineStartingWithDashesIsContent(t *testing.T) {
	diff := "--- a/README.md\n+++ b/README.md\n@@ -10,4 +10,3 @@\n context\n---port N\n+++count M\n more\n"
	html := highlightDiffFor("README.md", diff, nil)

	if !strings.Contains(html, `data-line="11" data-side="old"`) {
		t.Fatalf("deleted --port line was not anchored to old line 11:\n%s", html)
	}
	if !strings.Contains(html, `data-line="11" data-side="new"`) {
		t.Fatalf("added ++count line was not anchored to new line 11:\n%s", html)
	}
	// " more" is the second context line: old 12, new 12.
	if !strings.Contains(html, `data-line="12" data-side="new"> more`) {
		t.Fatalf("context after the dashed lines is misnumbered:\n%s", html)
	}
}

func TestFileHeadersStillDetected(t *testing.T) {
	diff := "diff --git a/x.go b/x.go\nindex 1..2 100644\n--- a/x.go\n+++ b/x.go\n@@ -1,2 +1,2 @@\n a\n-b\n+c\n"
	html := highlightDiffFor("x.go", diff, nil)
	if strings.Contains(html, `data-line="1" data-side="old">--- a/x.go`) {
		t.Fatal("the --- file header was treated as content")
	}
	if !strings.Contains(html, `data-line="2" data-side="old">-b`) {
		t.Fatalf("deletion not anchored to old line 2:\n%s", html)
	}
	if !strings.Contains(html, `data-line="2" data-side="new">+c`) {
		t.Fatalf("addition not anchored to new line 2:\n%s", html)
	}
}

// The walk rows are buttons so clicking one opens the drawer. A button without
// its chrome reset lays out at its intrinsic width, which turned the report's
// primary list into a two-column jumble of centred text.
func TestWalkRowsAreStyledAsRowsNotButtons(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 1}},
		Change: &change.Set{Files: []change.File{
			{Path: "a.go", Areas: []string{"code"}},
			{Path: "b.go", Areas: []string{"code"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	styleEnd := strings.Index(html, "</style>")
	ruleStart := strings.Index(html[:styleEnd], ".walk-row.jump{")
	if styleEnd < 0 || ruleStart < 0 {
		t.Fatal("report must embed a .walk-row.jump style rule before </style>")
	}
	css := html[:styleEnd]
	rule := css[ruleStart:]
	ruleEnd := strings.Index(rule, "}")
	if ruleEnd < 0 {
		t.Fatal(".walk-row.jump rule must be closed")
	}
	rule = rule[:ruleEnd]
	for _, want := range []string{"display:block", "width:100%", "text-align:left"} {
		if !strings.Contains(rule, want) {
			t.Errorf(".walk-row.jump must set %s, got %q", want, rule)
		}
	}
}

func TestWalkRowsAreControlsThatCarryFindingCounts(t *testing.T) {
	rep := &findings.Report{
		Coverage: findings.Coverage{ChangedFiles: 2, ExaminedFiles: 1},
		Findings: []findings.Finding{{
			File: "a.go", Line: 3, Rule: "migration-modified-after-merge",
			Severity: findings.SeverityError, Message: "boom",
		}},
		Substrates: []findings.SubstrateStatus{
			{Name: "migrations", State: findings.SubstrateRan},
		},
	}
	ch := &change.Set{Files: []change.File{
		{Path: "a.go", Status: "modified", Added: 1, Areas: []string{"code"}},
		{Path: "b.go", Status: "modified", Added: 1, Areas: []string{"code"}},
	}}

	html, err := HTML(HTMLInput{Report: rep, Change: ch})
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(html, `data-jump="a.go"`) {
		t.Fatal("walk rows must be jump controls")
	}
	if !strings.Contains(html, "1 finding<") {
		t.Fatal("a file carrying a finding must say so in the walk")
	}
}

func TestFindingRendersAgentVerdict(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Findings: []findings.Finding{{
				File: "a.go", Line: 3, Rule: "suppression-added", Severity: findings.SeverityInfo,
				Message: "this change adds a nolint directive",
				Verdict: &findings.Verdict{Ruling: "rule-noisy", Rationale: "errcheck is noisy here", Source: findings.SourceLLM},
			}},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1 @@\n+x //nolint\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "rule-noisy") {
		t.Error("the agent's ruling must render on the finding card")
	}
	if !strings.Contains(html, "errcheck is noisy here") {
		t.Error("the rationale must render")
	}
	if !strings.Contains(html, `class="tag vd"`) {
		t.Error("the verdict needs its own tag, distinct from the deterministic finding")
	}
}

func TestExpandForFindingsAddsContextForOffDiffLine(t *testing.T) {
	dir := t.TempDir()
	src := "l1\nl2\nl3\nl4\nl5\nl6\nl7\nBAD()\nl9\nl10\n"
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	// The diff only touches line 1; the finding is on line 8, far outside the
	// default 3-line context, so it is not in the diff at all.
	diff := "@@ -1 +1 @@\n-old1\n+l1\n"
	out := expandForFindings(dir, "a.go", diff, []int{8})
	if !strings.Contains(out, "BAD()") {
		t.Fatalf("expected a context window around the off-diff finding line:\n%s", out)
	}
	// After highlighting, the finding line is addressable, so open() can mark it.
	if !strings.Contains(highlightDiffFor("a.go", out, nil), `data-line="8"`) {
		t.Fatalf("the finding line must become addressable:\n%s", out)
	}
}

func TestHighlightDiffForStripesCoverage(t *testing.T) {
	diff := "@@ -1,2 +1,2 @@\n a\n+ran\n+missed\n"
	cov := map[int]bool{2: true, 3: false}
	html := highlightDiffFor("x.go", diff, cov)
	if !strings.Contains(html, `data-line="2" data-side="new" data-cov="hit"`) {
		t.Errorf("a covered head line must carry data-cov=hit:\n%s", html)
	}
	if !strings.Contains(html, `data-line="3" data-side="new" data-cov="miss"`) {
		t.Errorf("an uncovered head line must carry data-cov=miss:\n%s", html)
	}
	if strings.Contains(html, `data-cov`) != true {
		t.Fatal("expected coverage stripes")
	}
	// A line the profile does not mention is not coverable and must not stripe.
	if strings.Contains(html, `data-line="1" data-side="new" data-cov`) {
		t.Errorf("a non-coverable line must not be striped:\n%s", html)
	}
}

func TestExpandForFindingsSkipsLinesAlreadyInDiff(t *testing.T) {
	diff := "@@ -1,2 +1,2 @@\n-a\n+BAD()\n b\n"
	out := expandForFindings(t.TempDir(), "a.go", diff, []int{1})
	if out != diff {
		t.Fatalf("a finding line already in the diff must not add context:\n%s", out)
	}
}

// The agent's review folds into the report: an overview section, a per-file
// summary in the drill-in, its comment on the line marked as the agent's, and
// the verdict's fix recommendation on the card.
func TestReportRendersAgentReview(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Agent: &findings.AgentReview{
				Overview: "Adds a retry loop to the client.",
				Files:    map[string]string{"a.go": "reworked the retry path"},
			},
			Findings: []findings.Finding{{
				File: "a.go", Line: 2, Rule: "agent-comment", Category: findings.CategoryReview,
				Severity: findings.SeverityWarning, Message: "this can loop forever",
				Source:  findings.SourceLLM,
				Verdict: &findings.Verdict{Ruling: "should-fix", Fix: "add a max-attempts bound", Source: findings.SourceLLM},
			}},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1,2 +1,2 @@\n x\n+y\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-nav="review"`, `id="review"`, "Adds a retry loop to the client.",
		"reworked the retry path", "this can loop forever", "add a max-attempts bound",
		`class="tag det">agent`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("report is missing %q", want)
		}
	}
}

// The uncovered-files list is clickable: each opens the drawer for that file at
// its first uncovered line, so a reviewer can jump from the gap to the code.
func TestCoverageGapsAreClickable(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1, Diff: &cover.Result{
				Profile: "coverage.out", Lines: 4, Covered: 2, Percent: 50,
				Uncovered: []cover.FileGap{{Path: "a.go", Lines: []int{7, 9}}},
			}},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1,9 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`class="cov-jump"`, `data-jump="a.go"`, `data-line="7"`} {
		if !strings.Contains(html, want) {
			t.Errorf("coverage gap should be a drawer link; missing %q", want)
		}
	}
}

// A gomutants report folds into the report: a Mutation section, a clickable
// survivor that opens the drawer at the line, the mutator and its uncaught
// change, and the survived line tagged on the file store for the drawer marker.
func TestReportRendersMutationSurvivors(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Mutation: &mutation.Result{
				Report: "mutants.json", Killed: 2, Lived: 1,
				Survived: []mutation.FileSurvivors{{Path: "a.go", Mutants: []mutation.Mutant{
					{Line: 7, Mutator: "CONDITIONALS_BOUNDARY", Original: "x > 0", Replacement: "x >= 0"},
				}}},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1,7 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`data-nav="mutation"`, `id="mutation"`, `class="mut-jump"`, `data-jump="a.go"`,
		`data-line="7"`, "CONDITIONALS_BOUNDARY", `data-survived="7"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("mutation report is missing %q", want)
		}
	}
}

// A mutant whose test run failed on the runner is not a killed one. It renders
// as its own paragraph with the lines named, and the repro command comes with
// it, because reading a failed run is where someone wants to re-run it.
func TestReportRendersMutantsThatCouldNotBeRun(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Mutation: &mutation.Result{
				Report: "mutants.json", Killed: 2, Infra: 1, Equivalent: 1,
				Unreliable: []mutation.FileSurvivors{{Path: "a.go", Mutants: []mutation.Mutant{
					{Line: 7, Mutator: "RETURN_ZERO", ID: "a.go:F:RETURN_ZERO#1", Key: "a.go:F:RETURN_ZERO#1"},
				}}},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1,7 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"could not be run", "gomutants --run-mutant-id", "equivalent", `data-line="7"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("the mutation section is missing %q", want)
		}
	}
	if strings.Contains(html, `data-survived="7"`) {
		t.Error("a mutant that never ran must not stripe the line as a survivor")
	}
}

// An agent's verdict on a surviving mutant renders beside it in the Mutation
// section.
func TestReportRendersMutationVerdict(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Mutation: &mutation.Result{
				Report: "mutants.json", Lived: 1,
				Survived: []mutation.FileSurvivors{{Path: "a.go", Mutants: []mutation.Mutant{{
					Line: 7, Mutator: "RETURN_TRUE", Key: "a.go:7:RETURN_TRUE",
					Verdict: &mutation.Verdict{Ruling: "equivalent", Rationale: "no behavior change", Source: "llm"},
				}}}},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1,7 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"equivalent", "no behavior change"} {
		if !strings.Contains(html, want) {
			t.Errorf("mutation verdict is missing %q", want)
		}
	}
}

// The report folds away exactly what the pull request holds back, so a reader
// who has both in front of them sees one review and not two. An unsure info
// remark is folded; an unsure warning is not, because the reviewer is told to
// report a defect it suspects and a fold would take back the invitation.
// Folded away is not discarded: the card has to stay reachable, and the reader
// has to be told it exists.
func TestLowConfidenceFindingsAreFoldedAwayButStayReachable(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Findings: []findings.Finding{
				{File: "a.go", Line: 3, Rule: "sure-thing", Severity: findings.SeverityError,
					Message: "this breaks", Source: findings.SourceLLM, Confidence: findings.ConfidenceHigh},
				{File: "a.go", Line: 9, Rule: "hunch", Severity: findings.SeverityInfo,
					Message: "this might leak a goroutine", Source: findings.SourceLLM,
					Confidence: findings.ConfidenceLow},
				{File: "a.go", Line: 5, Rule: "unsure-warning", Severity: findings.SeverityWarning,
					Message: "this might drop the second write", Source: findings.SourceLLM,
					Confidence: findings.ConfidenceLow},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "a.go", Language: "go", Diff: "@@ -1 +1,9 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	fold := strings.Index(html, `<details class="fold">`)
	if fold < 0 {
		t.Fatal("a low-confidence finding must render inside a fold, not as a card in the list")
	}
	if !strings.Contains(html, "1 agent finding folded away") {
		t.Error("the summary must say how many are folded, so the reader knows they exist")
	}
	// Reachable means inside the fold and nowhere else: before it, it was
	// never folded; after it, the fold is a label over an empty box.
	low := strings.Index(html, `data-rule="hunch"`)
	shut := strings.Index(html[fold:], "</details>")
	if low < fold || shut < 0 || low > fold+shut {
		t.Error("the low-confidence card must render inside the fold")
	}
	if high := strings.Index(html, `data-rule="sure-thing"`); high < 0 || high > fold {
		t.Error("a confident finding must stay in the list, above the fold")
	}
	if warn := strings.Index(html, `data-rule="unsure-warning"`); warn < 0 || warn > fold {
		t.Error("an unsure warning must stay in the list, above the fold")
	}
	// Confidence has to be legible on the cards that do render, or a reader
	// cannot tell a hedge from a measurement.
	if !strings.Contains(html, `<span class="tag">high confidence</span>`) {
		t.Error("confidence must render as a tag beside severity and rule")
	}
}

// An agent comment arrives with its whole remark in Message. Rendered straight
// into the h3, it produced headings over 1000 characters, eleven lines of bold
// prose, where the deterministic card beside it has a one-line title. That is
// well past the ten-second orientation the briefing exists for.
func TestLongAgentMessageSplitsIntoHeadingAndBody(t *testing.T) {
	long := "The migration adds a NOT NULL column with no default, so every row " +
		"already in `users` violates it the moment this deploys. Backfill first " +
		"with `UPDATE users`, then add the constraint in a second migration. " +
		"<script>alert(1)</script>"
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Findings: []findings.Finding{
				{File: "m.sql", Line: 12, Rule: "schema-risk", Severity: findings.SeverityError,
					Message: long, Source: findings.SourceLLM},
				{File: "m.sql", Line: 1, Rule: "suppression-added", Severity: findings.SeverityInfo,
					Message: "this change adds a nolint directive"},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "m.sql", Diff: "@@ -1 +1,12 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	head := "<h3>The migration adds a NOT NULL column with no default, so every row already in `users` violates it the moment this deploys.</h3>"
	if !strings.Contains(html, head) {
		t.Error("the heading must be the first sentence only, not the whole remark")
	}
	if !strings.Contains(html, `<p class="msg">Backfill first with <code>UPDATE users</code>, then add the constraint in a second migration.`) {
		t.Error("the rest of the message must render as body text, with its code spans marked up")
	}
	if strings.Contains(html, "<script>alert(1)</script>") {
		t.Error("the body must be escaped before code spans are applied, or it is an injection point")
	}
	// A message short enough to be a title is still exactly a title.
	if !strings.Contains(html, "<h3>this change adds a nolint directive</h3>") {
		t.Error("a short message must render as it always has, with no body")
	}
}

// A correlation names the priors it builds on instead of restating them, which
// only works if the report resolves the reference. Markdown did; HTML rendered
// nothing, so the connection was visible on one of the two reports only.
func TestCorrelationNamesItsPriorOnTheCard(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{
			Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1},
			Findings: []findings.Finding{
				{File: "m.sql", Line: 4, Rule: "migration-not-null-no-default", ID: "f1a2b3c4",
					Severity: findings.SeverityError, Message: "adds NOT NULL"},
				{File: "s.go", Line: 9, Rule: "correlation", Severity: findings.SeverityWarning,
					Message: "the writer here is the one that will fail", Source: findings.SourceLLM,
					RelatedFindings: []string{"f1a2b3c4", "e7e7e7e7"}},
			},
		},
		Change: &change.Set{Files: []change.File{{Path: "s.go", Diff: "@@ -1 +1,9 @@\n+x\n"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `builds on <code>migration-not-null-no-default</code> at m.sql:4 <span class="id">f1a2b3c4</span>`) {
		t.Error("the correlation card must name the prior's rule, location, and short id")
	}
	// A reference to a finding this run does not have is dropped rather than
	// rendered as a broken link.
	if strings.Contains(html, "e7e7e7e7") {
		t.Error("an unresolvable reference must not render")
	}
}

// Supplied screenshots are embedded as data URIs so report.html stays one
// file, side by side when both sides exist, with the errors listed.
func TestInterfaceSectionEmbedsSuppliedScreenshots(t *testing.T) {
	uiChange := &change.Set{
		UITouched: true,
		Files:     []change.File{{Path: "web/src/App.tsx", Areas: []string{"ui"}}},
	}
	rep := &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1}}
	html, err := HTML(HTMLInput{Report: rep, Change: uiChange, Screenshots: &screenshots.Set{Routes: []screenshots.Route{
		{Slug: "home", Route: "/", Viewport: "1280x720", Before: []byte("B"), After: []byte("A"),
			ConsoleErrors: []string{"TypeError <x>"}},
		{Slug: "pay", After: []byte("P"), FailedRequests: []string{"POST /pay 500"}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`src="data:image/png;base64,Qg=="`, `src="data:image/png;base64,QQ=="`, `src="data:image/png;base64,UA=="`,
		">before<", ">after<", ">after the change<", "1280x720", "TypeError &lt;x&gt;", "POST /pay 500",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, "no routes were captured") {
		t.Error("the gap banner shows beside captured routes")
	}
	if !strings.Contains(html, `data-nav="interface"`) {
		t.Error("the sidebar has no entry for the section")
	}
}

// A caller who supplied screenshots of a change with no UI file still gets
// them shown: they asked for it.
func TestInterfaceSectionShowsWithoutUIFiles(t *testing.T) {
	rep := &findings.Report{Coverage: findings.Coverage{ChangedFiles: 1}}
	html, err := HTML(HTMLInput{Report: rep,
		Change:      &change.Set{Files: []change.File{{Path: "a.go", Areas: []string{"code"}}}},
		Screenshots: &screenshots.Set{Routes: []screenshots.Route{{Slug: "home", After: []byte("A")}}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `id="interface"`) {
		t.Error("no interface section")
	}
}

// A saved report shown in a frame has no server and no herdr pane. The page
// that frames it can take the queued comments through three messages.
func TestReportHandsCommentsToFramingPage(t *testing.T) {
	html, err := HTML(HTMLInput{
		Report: &findings.Report{BaseSHA: "abcdef0123456789", Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{
			Target: &target.Target{Kind: target.KindBranch, Head: "ffffffffffffffff", Label: "feat/x"},
			Files:  []change.File{{Path: "a.go", Diff: "@@ -1 +1 @@\n-a\n+b\n", Areas: []string{"code"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`window.parent !== window`,
		`ev.source !== window.parent`,
		`d.type !== "redline:host"`,
		`{type: "redline:ready"}`,
		`{type: "redline:send", text: agentPayload(items)}, hostOrigin)`,
		`hostOrigin = ev.origin`,
		`if (hostOn && !herdrOn)`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("report script missing %q", want)
		}
	}
	if strings.Count(html, `"redline:ready"`) != 1 {
		t.Error("the report should post redline:ready from one place only")
	}
}

// hostHarness runs the framing script of the report under node with a stub
// page around it. It prints one JSON object per scenario.
const hostHarness = `
const src = require("fs").readFileSync(0, "utf8");
function run(steps) {
  const listeners = [], posted = [], timers = [], labels = [];
  const parent = {postMessage: (m, o) => posted.push({m, o})};
  const win = {parent, addEventListener: (t, f) => listeners.push(f)};
  const btns = [0, 1].map(() => ({hidden: true, disabled: false, textContent: ""}));
  const els = {};
  const state = {saves: 0, sent: []};
  const body = ` + "`" + `
    var window = W, sendBtns = B, sendLabel = "Send to agent";
    function setSendLabel(t) { B.forEach(function (b) { b.textContent = t; }); }
    function flashSend(t) { setSendLabel(t); L.push(t); }
    function agentPayload() { return "payload"; }
    function save() { S.saves++; }
    var CSS = {escape: function (s) { return s; }};
    var document = {querySelector: function (q) { return {classList: {add: function () { S.sent.push(q); }}}; }};
    var setTimeout = function (f, ms) { T.push({f: f, ms: ms}); return T.length; };
    var clearTimeout = function (id) { if (T[id - 1]) T[id - 1].f = null; };
    ` + "`" + ` + src + ` + "`" + `
    return {fire: function (d, origin) { listeners.forEach(function (f) { f({source: window.parent, origin: origin, data: d}); }); },
            send: sendToHost};
  ` + "`" + `;
  const api = new Function("W", "B", "L", "S", "T", "listeners", body)(win, btns, labels, state, timers, listeners);
  const items = [{id: "a"}, {id: "b"}];
  steps(api, items, {btns, posted, timers, labels, state});
  return {btns: btns.map(b => ({hidden: b.hidden, disabled: b.disabled, text: b.textContent})),
          sent: items.map(i => !!i.sent), saves: state.saves, labels, posted: posted.filter(p => p.m.type === "redline:send").length,
          waits: timers.map(t => t.ms)};
}
const host = (api) => api.fire({type: "redline:host", send: true}, "https://studio.example");
const out = {};
out.ok = run((api, items) => { host(api); api.send(items); api.fire({type: "redline:sent", ok: true}, "https://studio.example"); });
out.fail = run((api, items) => { host(api); api.send(items); api.fire({type: "redline:sent", ok: false, error: "<b>no pane</b>"}, "https://studio.example"); });
out.pending = run((api, items) => { host(api); api.send(items); });
out.timeout = run((api, items, c) => { host(api); api.send(items); c.timers[0].f(); });
out.hide = run((api) => { host(api); api.fire({type: "redline:host", send: false}, "https://studio.example"); });
out.reshow = run((api) => { host(api); api.fire({type: "redline:host", send: false}, "https://studio.example"); host(api); });
out.hidePending = run((api, items, c) => { host(api); api.send(items); api.fire({type: "redline:host", send: false}, "https://studio.example"); if (c.timers[0].f) c.timers[0].f(); });
console.log(JSON.stringify(out));
`

type hostRun struct {
	Btns []struct {
		Hidden   bool
		Disabled bool
		Text     string
	}
	Sent   []bool
	Saves  int
	Labels []string
	Posted int
	Waits  []int
}

// The framing script is cut out of the rendered page and run with stubs for
// the page around it, so the answer handling is exercised and not only
// present in the text.
func TestFramedReportWaitsForHostAnswer(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	html, err := HTML(HTMLInput{
		Report: &findings.Report{BaseSHA: "abcdef0123456789", Coverage: findings.Coverage{ChangedFiles: 1, ExaminedFiles: 1}},
		Change: &change.Set{
			Target: &target.Target{Kind: target.KindBranch, Head: "ffffffffffffffff", Label: "feat/x"},
			Files:  []change.File{{Path: "a.go", Diff: "@@ -1 +1 @@\n-a\n+b\n", Areas: []string{"code"}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(html, "  var herdrOn = false;")
	end := strings.Index(html, "  function send() {")
	if start < 0 || end < start {
		t.Fatal("framing script not found in the report")
	}
	cmd := exec.Command("node", "-e", hostHarness)
	cmd.Stdin = strings.NewReader(html[start:end])
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, raw)
	}
	var got map[string]hostRun
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("harness output: %v\n%s", err, raw)
	}
	allSent := func(r hostRun) bool { return r.Sent[0] && r.Sent[1] }
	noneSent := func(r hostRun) bool { return !r.Sent[0] && !r.Sent[1] }

	if r := got["ok"]; !allSent(r) || r.Saves != 1 || r.Btns[0].Text != "Sent" || r.Btns[0].Disabled {
		t.Errorf("ok true should mark sent and save: %+v", r)
	}
	if r := got["fail"]; !noneSent(r) || r.Saves != 0 || r.Btns[0].Disabled || r.Btns[0].Text != "Not sent: <b>no pane</b>" {
		t.Errorf("ok false should keep the queue and show the error text: %+v", r)
	}
	if r := got["pending"]; !noneSent(r) || !r.Btns[0].Disabled || r.Btns[0].Text != "Sending" || r.Posted != 1 {
		t.Errorf("before the answer the buttons say Sending and nothing is marked: %+v", r)
	}
	if r := got["timeout"]; !allSent(r) || r.Saves != 1 || len(r.Waits) != 1 || r.Waits[0] != 10000 || r.Btns[0].Disabled {
		t.Errorf("no answer in 10 seconds should mark sent: %+v", r)
	}
	if r := got["hide"]; !r.Btns[0].Hidden || !r.Btns[1].Hidden {
		t.Errorf("send false should hide the buttons: %+v", r)
	}
	if r := got["hidePending"]; !noneSent(r) || r.Saves != 0 || !r.Btns[0].Hidden || r.Btns[0].Disabled {
		t.Errorf("send false during a pending send should keep the queue: %+v", r)
	}
	if r := got["reshow"]; r.Btns[0].Hidden || r.Btns[1].Hidden {
		t.Errorf("send true after send false should show the buttons: %+v", r)
	}
}
