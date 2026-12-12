// Package run wires panes to a repository and produces one Report.
package run

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/chrisophus/redline/internal/change"
	"github.com/chrisophus/redline/internal/cover"
	"github.com/chrisophus/redline/internal/envelope"
	"github.com/chrisophus/redline/internal/feedback"
	"github.com/chrisophus/redline/internal/findings"
	"github.com/chrisophus/redline/internal/gitx"
	"github.com/chrisophus/redline/internal/harness"
	"github.com/chrisophus/redline/internal/houserules"
	"github.com/chrisophus/redline/internal/instructions"
	"github.com/chrisophus/redline/internal/mutation"
	"github.com/chrisophus/redline/internal/pane"
	"github.com/chrisophus/redline/internal/pane/lint"
	"github.com/chrisophus/redline/internal/pane/migrations"
	"github.com/chrisophus/redline/internal/pane/openapi"
	"github.com/chrisophus/redline/internal/pane/parity"
	"github.com/chrisophus/redline/internal/pane/testdelta"
	"github.com/chrisophus/redline/internal/precedent"
	"github.com/chrisophus/redline/internal/provider"
	"github.com/chrisophus/redline/internal/screenshots"
	"github.com/chrisophus/redline/internal/target"
)

// Options configures one run.
type Options struct {
	Dir      string // any directory inside the repository
	Base     string // base ref; merge-base with HEAD is used
	Upstream string // branch new migrations must not collide with
	MigDir   string // optional migrations directory filter

	// These point Redline at something other than the working tree. Each is
	// observed in the caller's own checkout when it already sits on that
	// revision with nothing modified, and in a detached worktree otherwise,
	// so the user's checkout is never moved.
	PR     string
	Branch string
	Commit string
	// PRSnapshot is a file from `redline snapshot`. With PR it replaces every
	// call to gh and every fetch (see target.Snapshot).
	PRSnapshot string
	Range      string
	Out        string // evidence directory; excluded from the change like .redline/

	// AllowMissingCoverage skips the fail-fast check for configured coverage
	// harness profiles. Other configured profiles (mutation, etc.) still apply.
	AllowMissingCoverage bool
	// SkipLint omits lint delta, suppression, and configuration panes.
	SkipLint bool
	// SkipContext gathers no context beyond the diff: no provider runs, and no
	// repository rule or neighbouring file is read. It exists to review one
	// change with context and without and compare the two.
	SkipContext bool
	// Screenshots is a folder of pictures the caller took of the changed
	// routes (see internal/screenshots). Empty means none were supplied and
	// the ui area stays an unbuilt check.
	Screenshots string

	// Progress is called with a line worth printing while the run is
	// working. Nil keeps the library silent, which is what the tests and any
	// embedding caller want; the command wires it to stderr.
	Progress func(string)
	// Debug is called with what --verbose adds: each pane as it starts and
	// finishes, and the command line each context provider ran. Nil prints
	// none of it.
	Debug func(string)
}

// say prints a line every run prints.
func (o Options) say(format string, args ...any) {
	if o.Progress != nil {
		o.Progress(fmt.Sprintf(format, args...))
	}
}

// verbose prints a line only --verbose prints.
func (o Options) verbose(format string, args ...any) {
	if o.Debug != nil {
		o.Debug(fmt.Sprintf(format, args...))
	}
}

// took renders how long a step ran, for the end of a progress line. Empty
// under a second: "in 0s" beside a pane that read one file says nothing.
func took(since time.Time) string {
	d := time.Since(since).Round(time.Second)
	if d < time.Second {
		return ""
	}
	return " in " + d.String()
}

// paneLabel is a pane's name as a progress line says it. Every pane is
// "redline/<something>" on the report, where the prefix says whose finding
// it is; on the terminal every line is already Redline's.
func paneLabel(name string) string {
	return strings.TrimPrefix(name, "redline/")
}

// Result is a report plus the per-pane renders backing section 1 and the
// evidence artifacts findings point at.
type Result struct {
	Report   findings.Report
	Renders  []pane.Render
	Evidence map[string]pane.Artifact
	Target   *target.Target
	// Change is the file-by-file account of the diff the report renders its
	// walkthrough and drill-in sections from.
	Change *change.Set
	// LineCoverage overlays the profile onto the diff: per changed .go file,
	// each coverable line mapped to whether a test ran it. Nil when no profile.
	LineCoverage map[string]map[int]bool

	// Envelopes is the resolved context, one per language provider that ran.
	// It is produced here, in the deterministic wave, so `redline review` is
	// a pure function of a saved session and a frozen fixture carries the
	// exact input its review was given.
	Envelopes []*envelope.Envelope
	// ContextAbsent names providers that were configured and did not run. A
	// provider that errors degrades to a missing input rather than blocking
	// anything, and the eval needs to tell a genuine miss from a gap.
	ContextAbsent []string

	// PriorReview is what this pull request already heard from Redline and
	// what people said back. Present for a PR target only: there is nowhere
	// else a conversation could have happened.
	//
	// Observed here rather than fetched by `review`, so the review stays a
	// pure function of a saved session and a fixture carries the conversation
	// it was reviewed against.
	PriorReview []feedback.Thread `json:"priorReview,omitempty"`

	// Screenshots is what the caller supplied, pictures included, so the HTML
	// report can be re-rendered from the session alone. Nil when none.
	Screenshots *screenshots.Set
}

// Run executes every applicable pane. Applicability is computed from the diff,
// never chosen by a caller: if the caller decides which checks to run, coverage
// becomes a sample from a distribution and a check can be silently skipped.
func Run(opts Options) (*Result, error) {
	began := time.Now()
	tgt, err := target.Resolve(target.Options{
		Dir: opts.Dir, PR: opts.PR, Branch: opts.Branch,
		Commit: opts.Commit, Range: opts.Range, Base: opts.Base,
		Snapshot: opts.PRSnapshot, Warn: opts.Progress,
	})
	if err != nil {
		return nil, err
	}
	// Panes observe the target's directory, which is either the caller's own
	// checkout or a detached worktree at the head commit. Either way "the
	// working tree" and "the revision under review" are the same thing, so
	// no pane needs to know which kind of target it is looking at.
	//
	// The reader does, though. Which tree was observed decides whether the
	// harness artifacts around it were the caller's or a bare checkout's,
	// and a run that reported coverage as missing because it was looking at
	// a worktree is indistinguishable from one where the tests are untested
	// unless it says so.
	if opts.Progress != nil {
		opts.Progress(fmt.Sprintf("observing %s in %s", tgt.Describe(), describeTree(tgt)))
	}
	repo, err := gitx.Open(tgt.Dir)
	if err != nil {
		return nil, err
	}
	if tgt.Base != "" {
		opts.Base = tgt.Base
	}
	baseRef := resolveRef(repo, opts.Base)
	if baseRef == "" {
		return nil, fmt.Errorf("cannot determine a base revision: tried %s. "+
			"Pass --base REF, or make a first commit if this repository has none",
			strings.Join(defaultRefs, ", "))
	}
	baseSHA, err := repo.MergeBase(baseRef)
	if err != nil {
		return nil, fmt.Errorf("base %q: %w", baseRef, err)
	}
	changed, err := repo.ChangedPaths(baseSHA)
	if err != nil {
		return nil, err
	}
	changed = excludeOwnOutput(changed, opts.Out, repo.Root)

	configRoot := harnessConfigRoot(opts.Dir, tgt)
	// exclude covers the generators that say nothing about themselves: no
	// marker in the file, no name only a generator would write. Without it
	// such a tree has no way to keep its machine output out of a review.
	exclude, err := change.LoadExclude(configRoot)
	if err != nil {
		return nil, err
	}

	// Generated output leaves the change here, before any pane or the report
	// sees it, so the coverage denominator counts files a reviewer would
	// actually read. What was dropped is recorded and shown: an exclusion the
	// reader cannot see is indistinguishable from a file that never changed.
	changed, generated := change.Generated(tgt.Dir, changed, repo.AttrSet("linguist-generated", changed), exclude)

	cfg, err := harness.Load(configRoot)
	if err != nil {
		return nil, err
	}
	prepared := map[string]bool{}
	roots := harness.Roots{Observe: tgt.Dir, Origin: originCoverageDir(opts.Dir, tgt), Caller: configRoot}
	if err := harness.Require(roots, changed, cfg, harness.RequireOpts{
		SkipCoverage: opts.AllowMissingCoverage,
	}); err != nil {
		return nil, err
	}
	if cfg != nil {
		if _, err := harness.PrepareWorktree(tgt.Dir, configRoot, changed, cfg, prepared); err != nil {
			return nil, err
		}
	}

	res := &Result{Evidence: map[string]pane.Artifact{}, Target: tgt, Report: findings.Report{
		BaseRef: baseRef,
		BaseSHA: baseSHA,
		Scope:   changed,
	}}

	panes := []pane.Pane{
		&migrations.Pane{Repo: repo, UpstreamRef: resolveRef(repo, opts.Upstream, baseRef), Dir: opts.MigDir},
		&openapi.Pane{Repo: repo},
	}
	if !opts.SkipLint {
		panes = append(panes,
			&lint.Delta{Repo: repo, Harness: cfg, HarnessRoot: configRoot, Prepared: prepared},
			&lint.Suppressions{Repo: repo},
			&lint.Config{Repo: repo},
		)
	}
	panes = append(panes,
		&testdelta.Pane{Repo: repo},
		&parity.Pane{Repo: repo},
	)

	// Every path in the tree under review, listed once and only if a pane
	// turns out to have nothing in the change to look at. It answers a
	// different question from scope: not "does this pane apply to the change"
	// but "does this pane apply to the repository". A repository with no
	// migrations gets no mention of migrations; one whose migrations this
	// change did not touch is told so, quietly.
	var allPaths []string
	listAll := func() []string {
		if allPaths != nil {
			return allPaths
		}
		var blobs map[string]string
		var lerr error
		if tgt.Head == "" {
			blobs, lerr = repo.WorktreeBlobs()
		} else {
			blobs, lerr = repo.Blobs(tgt.Head)
		}
		if lerr != nil {
			// Unknown whether the pane applies: fall back to saying it was
			// skipped, the state that still gets a line on the report.
			allPaths = []string{}
			return allPaths
		}
		allPaths = make([]string, 0, len(blobs))
		for path := range blobs {
			allPaths = append(allPaths, path)
		}
		sort.Strings(allPaths)
		return allPaths
	}

	// Scoped before any pane runs, so the line naming what is about to run
	// can be printed before the wait it explains. Lint shells out to a linter
	// at base and at head, which is a minute of silence on a large tree, and
	// a person watching should know that is what the silence is.
	scopes := make([][]string, len(panes))
	var running []string
	for i, p := range panes {
		scopes[i] = p.Scope(changed)
		if len(scopes[i]) > 0 {
			running = append(running, paneLabel(p.Name()))
		}
	}
	if len(running) > 0 {
		opts.say("running %d pane(s) over %d file(s): %s", len(running), len(changed), strings.Join(running, ", "))
	}
	examined := map[string]bool{}
	for i, p := range panes {
		name := paneLabel(p.Name())
		status := findings.SubstrateStatus{Name: p.Name()}
		scope := scopes[i]
		for _, path := range scope {
			examined[path] = true
		}
		if len(scope) == 0 {
			// Scope over the whole tree is only consulted for a pane that will
			// not run, so the state it leaves behind in the pane is unused.
			if all := listAll(); len(all) > 0 && len(p.Scope(all)) == 0 {
				status.State = findings.SubstrateNotApplicable
				status.Detail = "the repository has no files this pane reads"
			} else {
				status.State = findings.SubstrateSkipped
				status.Detail = "this change touches none of the files this pane reads"
			}
			res.Report.Substrates = append(res.Report.Substrates, status)
			opts.verbose("%s: skipped, %s", name, status.Detail)
			continue
		}
		opts.verbose("%s: observing %d file(s)", name, len(scope))
		start := time.Now()
		out, err := runPane(p, baseSHA)
		if err != nil {
			// A pane that applied but did not run is recorded as failed and
			// as an unknown; it never reads as a pass. Said here as well as
			// on the report: `review --run` never prints the report, and a
			// lint pane that broke is the kind of thing a person would fix
			// before paying for the review that follows.
			opts.say("%s did not run: %v", name, err)
			status.State = findings.SubstrateFailed
			status.Detail = err.Error()
			res.Report.Substrates = append(res.Report.Substrates, status)
			res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
				Substrate: p.Name(),
				Message:   "pane applied to this change but did not run",
				Reason:    err.Error(),
			})
			continue
		}
		status.State = findings.SubstrateRan
		opts.verbose("%s: %d finding(s), %d confirmation(s), %d unknown(s)%s",
			name, len(out.Findings), len(out.Confirmations), len(out.Unknowns), took(start))
		res.Report.Substrates = append(res.Report.Substrates, status)
		res.Report.Findings = append(res.Report.Findings, out.Findings...)
		res.Report.Confirmations = append(res.Report.Confirmations, out.Confirmations...)
		res.Report.Unknowns = append(res.Report.Unknowns, out.Unknowns...)
		res.Report.Tools = append(res.Report.Tools, out.Tools...)
		res.Renders = append(res.Renders, out.Render)
		for id, a := range out.Evidence {
			res.Evidence[id] = a
		}
	}

	res.Report.Coverage = coverage(changed, examined)
	res.Report.Coverage.Generated = generated
	captured := loadScreenshots(opts, res)
	res.Report.Unknowns = append(res.Report.Unknowns, unbuiltPanes(changed, examined, captured)...)
	// Built here rather than after the panes because the staleness check
	// below needs it: a review is stamped with the change it was written
	// against, and comparing that needs the change assembled. Nothing
	// between here and where it used to be built touches the tree.
	res.Change = change.Build(repo, tgt, baseSHA, changed)
	res.Report.Coverage.GeneratedAdded, res.Report.Coverage.GeneratedRemoved =
		change.LineTotals(repo, baseSHA, tgt.Head, generated)
	// The agent's review, if it has written one. Loaded before Finalize so its
	// line comments become findings that get fingerprints stamped with the rest;
	// verdicts merge after, joining on those fingerprints. Never fatal: a run
	// reports facts with or without a reading, and a broken file is stated.
	review, verr := findings.LoadReview(filepath.Join(opts.Out, "review.json"))
	if verr != nil {
		res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
			Substrate: "redline/review",
			Message:   "review.json was present but could not be read, so no agent review was merged",
			Reason:    verr.Error(),
		})
	}
	if review != nil {
		// A review stamped with another change is not merged. review.json
		// lives beside the session and outlives it, so the previous
		// review of the previous target is exactly what is sitting there
		// when the next run writes over the session: one pull request's
		// review rendered onto another here, and `post` would have put it
		// on the wrong pull request.
		id := change.ReviewIdentity(res.Report.BaseSHA, res.Change)
		switch {
		case review.Revision == "":
			// Written by hand, which is the documented path and the one the
			// skill tells an agent to use, so it says nothing about which
			// change it is about. Taking it at its word once is right: it is
			// sitting in this run's own directory. Stamping it is what stops
			// the next run of a different change from doing the same, which
			// is the hole this guard had: every hand-written review was
			// exempt from it, and a review of one change rendered onto every
			// later one with nothing said.
			path := filepath.Join(opts.Out, "review.json")
			if err := findings.StampReview(path, id); err != nil {
				// Not fatal: this review is legitimately this change's, and
				// the run is not the place to fail over a file permission.
				// Said out loud, because the next run cannot refuse what
				// this one could not stamp.
				res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
					Substrate: "redline/review",
					Message:   "review.json was merged but could not be stamped with this change, so a later run cannot tell whether it is stale",
					Reason:    err.Error(),
				})
			}
		case review.Revision != id:
			res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
				Substrate: "redline/review",
				Message: fmt.Sprintf("review.json was written against %s and this change is %s, so no agent review was merged",
					review.Revision, id),
				Reason: "re-run `redline review` for this change, or delete review.json; a review of another revision " +
					"is worse than none, because it reads as this one",
			})
			review = nil
		}
	}
	if review != nil {
		res.Report.Findings = append(res.Report.Findings, review.CommentFindings()...)
		if review.Overview != "" || len(review.Files) > 0 || review.HeldBack != nil {
			res.Report.Agent = &findings.AgentReview{Overview: review.Overview, Recap: review.Recap,
				RecapSince: review.RecapSince, RecapFiles: review.RecapFiles, Files: review.Files, Note: review.Note,
				HeldBack: review.HeldBack}
		}
		if u, ok := reviewVerifyUnknown(review); ok {
			res.Report.Unknowns = append(res.Report.Unknowns, u)
		}
		if u, ok := reviewIncompleteUnknown(review); ok {
			res.Report.Unknowns = append(res.Report.Unknowns, u)
		}
	}
	if res.Report.Coverage.ExaminedFiles == 0 && len(changed) > 0 {
		// No pane looked at any of it. This is not a clean review and must
		// never render as one. Stated after the agent's comments merge, so
		// the reason can be honest about whether the findings list is empty.
		reason := "this change is entirely unexamined; the empty findings list below is not evidence of correctness"
		if len(res.Report.Findings) > 0 {
			reason = "no pane covers these files; the findings below come from the agent's review"
		}
		res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
			Substrate: "redline",
			Message:   fmt.Sprintf("none of the %d changed file(s) fall under any pane Redline currently ships", len(changed)),
			Reason:    reason,
		})
	}
	res.Report.Finalize()
	if review != nil {
		// A review file a skill wrote can still carry verdicts, and merging
		// them is the agent boundary: the packet is what goes into the model,
		// review JSON is what comes back, and Redline renders it. What
		// changed is that the model this command calls is no longer shown
		// the checks' findings and so is not asked to rule on them; a
		// verdict that arrives anyway is still the reader's.
		res.Report.MergeVerdicts(review.Verdicts)
	}
	findings.Sort(res.Report.Findings)

	if opts.SkipContext {
		// Recorded as a choice. The review reads unknowns under what no check
		// determined, and a provider that was never run must not read to it as
		// one that broke.
		res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message:   "context beyond the diff was not gathered: --no-context was passed",
			Reason:    "skipped on request, to compare a review with context against one without",
		})
	} else {
		res.Envelopes, res.ContextAbsent = resolveContext(&res.Report, opts, configRoot, tgt.Dir, baseSHA, changed)
	}
	// What this pull request already heard, and what people said back. Read
	// in the observing wave, not by `review`, for the reason every other input
	// is: `review` stays a pure function of the session, and a fixture frozen
	// from a real pull request carries the conversation it was reviewed
	// against. It is not a context envelope, so it does not go through the
	// provider path: nothing resolved it from the code and it speaks for no
	// files.
	res.PriorReview, res.ContextAbsent = priorReview(&res.Report, tgt, res.ContextAbsent)
	covDir := originCoverageDir(opts.Dir, tgt)
	attachDiffCoverage(&res.Report, res.Change, tgt.Dir, covDir, cfg)
	res.LineCoverage = lineCoverageOverlay(tgt.Dir, covDir, res.Change)
	attachMutation(&res.Report, res.Change, roots, cfg)
	if review != nil {
		mergeMutationVerdicts(res.Report.Mutation, review.MutationVerdicts)
	}
	recordMutationSubstrate(&res.Report, res.Change, cfg)
	// One line on what the run came to, for the reader who is not about to
	// read the report: `review --run` goes straight on to the model, and
	// --format json prints nothing a person reads. The unknowns count is the
	// one to look at, because it is where a pane or a provider that did not
	// run ends up.
	summary := fmt.Sprintf("observed %d file(s)%s: %d finding(s), %d confirmation(s), %d unknown(s)",
		len(changed), took(began), len(res.Report.Findings), len(res.Report.Confirmations), len(res.Report.Unknowns))
	if len(generated) > 0 {
		summary += fmt.Sprintf("; %d generated file(s) left out", len(generated))
	}
	opts.say("%s", summary)
	return res, nil
}

// describeTree names the tree the panes are about to read, because which one
// it is changes what they can see. A detached worktree carries none of the
// artifacts the harness reads.
func describeTree(tgt *target.Target) string {
	if tgt == nil {
		return "this checkout"
	}
	if tgt.Detached {
		return "a detached worktree (" + tgt.Dir + ")"
	}
	return "this checkout (" + tgt.Dir + ")"
}

// resolveContext runs the language providers this repository configured and
// collects their envelopes.
//
// Nothing here is fatal. A provider that is missing, broken, or slow leaves a
// gap in the context the review gets, and the gap is recorded as an unknown
// so a later empty review can be told apart from one that had nothing to work
// with. Redline links no provider and knows none by name: the registry finds
// them by config file and by .redline.yml.
func resolveContext(rep *findings.Report, opts Options, configRoot, observeRoot, baseSHA string, changed []string) ([]*envelope.Envelope, []string) {
	providers, err := provider.Detect(configRoot)
	if err != nil {
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message:   "a context provider is declared but could not be read, so its context is missing from the review",
			Reason:    err.Error(),
		})
	}
	var envs []*envelope.Envelope
	var absent []string
	spokenFor := make(map[string]bool, len(changed))
	for _, p := range providers {
		claimed := p.Claimed(changed)
		for _, path := range claimed {
			spokenFor[path] = true
		}
		if len(claimed) == 0 {
			continue
		}
		// Said before and after. A provider is an external program with a
		// five-minute allowance, and one of them may be calling a model, so
		// this is the other place a run goes quiet.
		opts.say("%s: resolving context for %d file(s)", p.Name, len(claimed))
		opts.verbose("%s: running %s", p.Name, p.CommandLine(baseSHA))
		start := time.Now()
		env, runErr := p.Run(observeRoot, baseSHA)
		if runErr != nil {
			opts.say("%s did not run: %v", p.Name, runErr)
			absent = append(absent, fmt.Sprintf("%s (context): %v", p.Name, runErr))
			rep.Unknowns = append(rep.Unknowns, findings.Unknown{
				Substrate: "redline/context",
				Message:   fmt.Sprintf("context provider %s claimed files in this change but did not run", p.Name),
				Reason:    runErr.Error(),
			})
			continue
		}
		if gap := contextGaps(p.Name, env); gap != nil {
			rep.Unknowns = append(rep.Unknowns, *gap)
		}
		if unknown := env.UnknownRoles(); len(unknown) > 0 {
			rep.Unknowns = append(rep.Unknowns, findings.Unknown{
				Substrate: "redline/context",
				Message:   fmt.Sprintf("%s tagged expansions with role(s) this Redline does not rank: %s", p.Name, strings.Join(unknown, ", ")),
				Reason:    "they are ranked last rather than dropped; a newer provider may want a newer Redline",
			})
		}
		opts.say("%s: %d expansion(s), %d note(s)%s", p.Name, len(env.Expansions), len(env.Notes), took(start))
		envs = append(envs, env)
	}
	// The repository's own rules, read from where GitHub's convention puts
	// them. No provider is configured for these and none should be: their
	// location is fixed, so resolving them needs no tool, no subprocess and
	// no model, which is what lets every run carry them.
	if env, err := houserules.Resolve(observeRoot, changed); err != nil {
		opts.say("%s did not run: %v", houserules.ProviderName, err)
		absent = append(absent, fmt.Sprintf("%s (context): %v", houserules.ProviderName, err))
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message:   "this repository's instruction files could not be read, so the review does not carry its rules",
			Reason:    err.Error(),
		})
	} else if env != nil {
		opts.verbose("%s: %d expansion(s)", houserules.ProviderName, len(env.Expansions))
		envs = append(envs, env)
	}
	// What the repository told its reviewer in its own configuration: the
	// rules a team wrote for particular paths, and the ones it learned from
	// having findings dismissed. Free, like the two above, and read from a
	// file the team commits and reviews.
	if env, err := instructions.Resolve(configRoot, changed); err != nil {
		opts.say("%s did not run: %v", instructions.ProviderName, err)
		absent = append(absent, fmt.Sprintf("%s (context): %v", instructions.ProviderName, err))
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message:   "the review rules in .redline.yml could not be read, so the review does not carry them",
			Reason:    err.Error(),
		})
	} else if env != nil {
		opts.verbose("%s: %d expansion(s)", instructions.ProviderName, len(env.Expansions))
		envs = append(envs, env)
	}
	// The file beside a changed one, matched by name. A convention a team
	// never wrote down still governs the review, and it lives in the code
	// rather than in any rules file: the directory listing is where it can be
	// read, and reading one costs nothing.
	if env, err := precedent.Resolve(observeRoot, changed); err != nil {
		opts.say("%s did not run: %v", precedent.ProviderName, err)
		absent = append(absent, fmt.Sprintf("%s (context): %v", precedent.ProviderName, err))
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message:   "the files beside the changed ones could not be listed, so the review does not carry what this repository already does",
			Reason:    err.Error(),
		})
	} else if env != nil {
		opts.verbose("%s: %d expansion(s)", precedent.ProviderName, len(env.Expansions))
		envs = append(envs, env)
	}
	// The union above is what the context block actually speaks for. A change
	// that is half Go and half something no provider covers would otherwise
	// ship a context block for the Go half and say nothing about the rest,
	// which reads as if the whole change was resolved. Name the gap, the same
	// honesty the lint pane gives a file no tool reads. A repository that
	// configured no providers at all promised no context in the first place,
	// so saying it of every file there would be noise, not a gap.
	if len(providers) > 0 {
		var uncovered []string
		for _, path := range changed {
			if !spokenFor[path] {
				uncovered = append(uncovered, path)
			}
		}
		if len(uncovered) > 0 {
			reason := "no configured provider speaks for them, so the context below covers the rest of the change only"
			if len(uncovered) <= 5 {
				reason = fmt.Sprintf("no configured provider speaks for %s, so the context below covers the rest of the change only", strings.Join(uncovered, ", "))
			}
			rep.Unknowns = append(rep.Unknowns, findings.Unknown{
				Substrate: "redline/context",
				Message:   fmt.Sprintf("%d changed file(s) fall outside every configured context provider's scope", len(uncovered)),
				Reason:    reason,
			})
		}
	}
	return envs, absent
}

// contextGaps turns a provider's notes into one unknown that says what it
// gathered as well as what it could not.
//
// One entry per note read as a row of failures: a run where gorefactor
// resolved 375 expansions and hit a span cap on a Makefile put seven "could
// not fully resolve this change" lines on the report, and a reader who sees
// seven of those reasonably concludes the context layer is broken. It was
// working. What was missing from the message is the denominator.
//
// So the counts lead. A provider that gathered nothing and reported a gap is
// a different fact from one that gathered hundreds and reported an edge, and
// the two now read differently.
func contextGaps(name string, env *envelope.Envelope) *findings.Unknown {
	if env == nil || len(env.Notes) == 0 {
		return nil
	}
	reason := strings.Join(env.Notes, "; ")
	total := len(env.Expansions)
	if total == 0 {
		return &findings.Unknown{
			Substrate: "redline/context",
			Message:   fmt.Sprintf("%s resolved no context for this change", name),
			Reason:    reason,
		}
	}
	return &findings.Unknown{
		Substrate: "redline/context",
		Message: fmt.Sprintf("%s resolved %d expansion(s) (%s) and reported %d gap(s)",
			name, total, roleTally(env), len(env.Notes)),
		Reason: reason,
	}
}

// roleTally counts an envelope's expansions by role, commonest first, so the
// unknown can say what shape the context it did gather had.
func roleTally(env *envelope.Envelope) string {
	counts := map[envelope.Role]int{}
	for _, x := range env.Expansions {
		counts[x.Role]++
	}
	roles := make([]envelope.Role, 0, len(counts))
	for r := range counts {
		roles = append(roles, r)
	}
	sort.Slice(roles, func(i, j int) bool {
		if counts[roles[i]] != counts[roles[j]] {
			return counts[roles[i]] > counts[roles[j]]
		}
		return roles[i] < roles[j]
	})
	parts := make([]string, 0, len(roles))
	for _, r := range roles {
		parts = append(parts, fmt.Sprintf("%d %s", counts[r], r))
	}
	return strings.Join(parts, ", ")
}

// attachDiffCoverage computes the number that stands in for reading the tests.
// It needs the per-file diffs, so it runs after change.Build. When no harness
// coverage profile is configured, a missing profile is left off the report.
func attachDiffCoverage(rep *findings.Report, ch *change.Set, dir, originDir string, cfg *harness.Config) {
	if ch == nil || len(ch.Files) == 0 {
		return
	}
	changed := make([]cover.Changed, 0, len(ch.Files))
	changedPaths := make([]string, 0, len(ch.Files))
	goFiles := 0
	for _, f := range ch.Files {
		if filepath.Ext(f.Path) != ".go" {
			continue
		}
		goFiles++
		changedPaths = append(changedPaths, f.Path)
		changed = append(changed, cover.Changed{Path: f.Path, Added: f.AddedLines})
	}
	rep.Coverage.CoverableFiles = goFiles
	if goFiles == 0 {
		return
	}
	requires := cfg != nil && cfg.RequiresCoverage(changedPaths)
	rep.Coverage.Diff = cover.Compute(dir, changed)
	if rep.Coverage.Diff == nil && originDir != "" && originDir != dir {
		rep.Coverage.Diff = cover.Compute(originDir, changed)
	}
	if !requires {
		return
	}
	switch {
	case rep.Coverage.Diff == nil:
		reason := "looked for coverage.out, cover.out, coverage.txt and c.out; run the suite with -coverprofile to get this number"
		reason += "; or run redline with --prepare when produce is configured"
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/tests",
			Message:   fmt.Sprintf("no coverage profile was found, so whether any test executes the %d changed Go file(s) is unknown", goFiles),
			Reason:    reason,
		})
	case rep.Coverage.Diff.Stale:
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/tests",
			Message:   fmt.Sprintf("the coverage profile %s is older than a file in this change, so its number does not describe the code under review", rep.Coverage.Diff.Profile),
			Reason:    "re-run the suite with -coverprofile",
		})
	}
}

// attachMutation reads a configured gomutants report when present. Unconfigured
// mutation profiles are ignored entirely.
func attachMutation(rep *findings.Report, ch *change.Set, roots harness.Roots, cfg *harness.Config) {
	if ch == nil || len(ch.Files) == 0 || cfg == nil {
		return
	}
	changed := make([]mutation.Changed, 0, len(ch.Files))
	for _, f := range ch.Files {
		if filepath.Ext(f.Path) != ".go" {
			continue
		}
		changed = append(changed, mutation.Changed{Path: f.Path, Added: f.AddedLines})
	}
	if len(changed) == 0 {
		return
	}
	for _, rel := range cfg.MutationPaths() {
		root := harness.ArtifactRoot(roots, rel)
		if root == "" {
			continue
		}
		if res := mutation.Compute(root, changed); res != nil {
			rep.Mutation = res
			return
		}
	}
}

// mergeMutationVerdicts attaches an agent's judgments to surviving mutants by
// key, after attachMutation has stamped each survivor's key. A verdict whose key
// matches no survivor is dropped, the same way MergeVerdicts drops an unmatched
// finding fingerprint. findings.Verdict is translated to mutation's own type so
// the two packages stay decoupled.
func mergeMutationVerdicts(res *mutation.Result, verdicts map[string]findings.Verdict) {
	if res == nil || len(verdicts) == 0 {
		return
	}
	for i := range res.Survived {
		for j := range res.Survived[i].Mutants {
			m := &res.Survived[i].Mutants[j]
			if v, ok := verdicts[m.Key]; ok {
				m.Verdict = &mutation.Verdict{Ruling: v.Ruling, Rationale: v.Rationale, Source: string(findings.SourceLLM)}
			}
		}
	}
}

// recordMutationSubstrate states mutation in substrates[] so findings.json shows
// whether gomutants ran, the way the panes do. Mutation is not a pane, it reads
// a report rather than observing two revisions, but a reader should still see
// "mutation: ran", a not-applicable row that renders nowhere when it is not
// configured, and a confirmation when every mutant on the added lines was killed.
func recordMutationSubstrate(rep *findings.Report, ch *change.Set, cfg *harness.Config) {
	configured := cfg != nil && len(cfg.MutationPaths()) > 0
	st, conf := mutationSubstrate(rep.Mutation, configured, hasGoFile(ch))
	rep.Substrates = append(rep.Substrates, st)
	if conf != nil {
		rep.Confirmations = append(rep.Confirmations, *conf)
	}
	if u := mutationUnknown(rep.Mutation); u != nil {
		rep.Unknowns = append(rep.Unknowns, *u)
	}
}

// mutationUnknown reports the mutants that failed on the runner rather than on
// the tests. gomutants marks them INFRA_ERROR: the test binary died for a
// reason that has nothing to do with the mutation, so the line's efficacy was
// not measured. That is an unknown and not a pass, and it is the difference
// between a suite that caught a break and a runner that ran out of memory
// before it could try.
func mutationUnknown(m *mutation.Result) *findings.Unknown {
	if m == nil || m.Infra == 0 {
		return nil
	}
	var where []string
	for _, fs := range m.Unreliable {
		for _, mt := range fs.Mutants {
			where = append(where, fmt.Sprintf("%s:%d", fs.Path, mt.Line))
		}
	}
	msg := fmt.Sprintf("%d mutant(s) on this change's added lines could not be run (%s reports INFRA_ERROR), "+
		"so whether a test catches a break on those lines is not known; they are not killed",
		m.Infra, m.Report)
	if len(where) > 0 {
		msg += ": " + strings.Join(where, ", ")
	}
	return &findings.Unknown{
		Substrate: "redline/mutation",
		Message:   msg,
		Reason:    "re-run gomutants on a runner with room; a single mutant re-runs with --run-mutant-id",
	}
}

// mutationSubstrate is the pure decision behind recordMutationSubstrate: given
// the diff-scoped result, whether a report is configured, and whether the change
// touches Go, it returns the substrate row and an optional all-killed
// confirmation. Split out so the states can be tested without a repository.
func mutationSubstrate(m *mutation.Result, configured, hasGo bool) (findings.SubstrateStatus, *findings.Confirmation) {
	const name = "redline/mutation"
	if m != nil {
		detail := fmt.Sprintf("%s: %d killed, %d survived on this change's added lines", m.Report, m.Killed, m.Lived)
		if m.Infra > 0 {
			detail += fmt.Sprintf(", %d could not be run", m.Infra)
		}
		if m.Equivalent > 0 {
			detail += fmt.Sprintf(", %d equivalent", m.Equivalent)
		}
		st := findings.SubstrateStatus{Name: name, State: findings.SubstrateRan, Detail: detail}
		// An all-killed confirmation is a statement that the added lines are
		// asserted. A run where mutants failed on the runner rather than on
		// the tests cannot support it: those mutants were never tried, and
		// reading them as caught is exactly the inflation INFRA_ERROR exists
		// to stop.
		if m.Lived == 0 && m.Killed > 0 && m.Infra == 0 {
			return st, &findings.Confirmation{
				Substrate: name,
				Rule:      "mutation-all-killed",
				Message:   fmt.Sprintf("every mutant on this change's added lines was killed (%d)", m.Killed),
			}
		}
		return st, nil
	}
	if !configured {
		return findings.SubstrateStatus{
			Name:   name,
			State:  findings.SubstrateNotApplicable,
			Detail: "no gomutants report configured in .redline.yml",
		}, nil
	}
	detail := "the gomutants report covers none of this change's added lines"
	if !hasGo {
		detail = "this change touches no Go file to mutate"
	}
	return findings.SubstrateStatus{Name: name, State: findings.SubstrateSkipped, Detail: detail}, nil
}

func hasGoFile(ch *change.Set) bool {
	if ch == nil {
		return false
	}
	for _, f := range ch.Files {
		if strings.HasSuffix(f.Path, ".go") {
			return true
		}
	}
	return false
}

// originCoverageDir returns the origin checkout's root when the reviewed
// revision is that checkout's current HEAD, so a coverage profile living there
// can stand in for the pristine worktree's absent one. It returns "" for any
// other revision (an older commit, another branch, a PR): that profile would
// not describe the reviewed code, and absence stays the honest answer. It also
// returns "" for a working-tree target, whose Dir already is the origin root.
func originCoverageDir(dir string, tgt *target.Target) string {
	if dir == "" {
		dir = "."
	}
	orig, err := gitx.Open(dir)
	if err != nil || orig.Root == tgt.Dir {
		return ""
	}
	head, err := orig.Head()
	if err != nil || head != tgt.Head {
		return ""
	}
	return orig.Root
}

// lineCoverageOverlay reads per-line coverage for the changed Go files from the
// same profile the coverage pane used: the worktree first, then the origin
// checkout when reviewing its HEAD. Empty when there is no profile. The diff
// then renders with no coverage stripe, which is the honest "nobody measured".
func lineCoverageOverlay(dir, originDir string, ch *change.Set) map[string]map[int]bool {
	if ch == nil {
		return nil
	}
	prof := cover.Load(dir)
	if prof == nil && originDir != "" && originDir != dir {
		prof = cover.Load(originDir)
	}
	if prof == nil {
		return nil
	}
	out := map[string]map[int]bool{}
	for _, f := range ch.Files {
		if filepath.Ext(f.Path) != ".go" {
			continue
		}
		if lc := prof.LineCoverage(f.Path); len(lc) > 0 {
			out[f.Path] = lc
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func runPane(p pane.Pane, baseSHA string) (pane.Result, error) {
	before, err := p.Observe(pane.Revision{Name: "base", Rev: baseSHA})
	if err != nil {
		return pane.Result{}, fmt.Errorf("observe base: %w", err)
	}
	after, err := p.Observe(pane.Worktree)
	if err != nil {
		return pane.Result{}, fmt.Errorf("observe worktree: %w", err)
	}
	return p.Diff(before, after)
}

// resolveRef returns the first ref that resolves: an explicit request, then
// each fallback, then the usual upstream names, so rung 1 needs no config
// file. An explicit ref is returned even if it does not resolve, so the caller
// reports the real failure instead of silently checking something else. When
// nothing resolves the result is empty, and the pane reports the check as
// undetermined rather than quietly checking nothing.
// defaultRefs are the branch names tried, in order, when none is given.
var defaultRefs = []string{"origin/main", "origin/master", "main", "master"}

func resolveRef(repo *gitx.Repo, want string, fallbacks ...string) string {
	if want != "" {
		return want
	}
	for _, candidate := range append(fallbacks, defaultRefs...) {
		if candidate != "" && repo.Exists(candidate) {
			return candidate
		}
	}
	return ""
}

// excludeOwnOutput drops Redline's own evidence directory from the change.
// Without this a second run reviews the first run's output, which inflates
// coverage with files nobody wrote and shows the reviewer their own report as
// part of the diff.
func excludeOwnOutput(changed []string, outDir, repoRoot string) []string {
	skip := ownOutputPrefixes(outDir, repoRoot)
	out := changed[:0:0]
	for _, path := range changed {
		if skippedPath(path, skip) {
			continue
		}
		out = append(out, path)
	}
	return out
}

func ownOutputPrefixes(outDir, repoRoot string) []string {
	prefixes := []string{".redline"}
	if outDir == "" {
		return prefixes
	}
	rel := filepath.ToSlash(filepath.Clean(outDir))
	if filepath.IsAbs(outDir) && repoRoot != "" {
		if r, err := filepath.Rel(repoRoot, outDir); err == nil && !strings.HasPrefix(r, "..") {
			rel = filepath.ToSlash(r)
		} else {
			// Evidence directory is outside the repo; nothing in the change
			// can be it.
			return prefixes
		}
	}
	rel = strings.TrimPrefix(rel, "./")
	if rel != "" && rel != ".redline" {
		prefixes = append(prefixes, rel)
	}
	return prefixes
}

func skippedPath(path string, prefixes []string) bool {
	path = filepath.ToSlash(path)
	for _, p := range prefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

// unbuilt names the check families the catalog specifies but Redline does not
// yet implement, and the area of the change each would have covered.
var unbuilt = []struct{ Area, Detail string }{
	// The breaking-change diff ships; what is still missing for api files the
	// pane did not claim is spec linting and any comparison against the code
	// that serves the contract.
	{"api", "vacuum spec linting, spec-vs-handler and observed-vs-declared response checks are not built"},
	{"ui", "checks 15-16 (before/after route screenshots, console and network errors) are not built"},
}

// unbuiltPanes reports, per area, that a part of this change falls under a
// check family Redline has specified but not yet shipped. Without this a
// reviewer cannot distinguish "the API pane found nothing" from "there is no
// API pane", and will assume the first.
//
// A caller who supplied screenshots has answered the ui check, so that area
// is left out when captured is true.
func unbuiltPanes(changed []string, examined map[string]bool, captured bool) []findings.Unknown {
	byArea := map[string]int{}
	for _, path := range changed {
		if examined[path] {
			continue
		}
		for _, area := range change.Areas(path) {
			byArea[area]++
		}
	}
	var out []findings.Unknown
	for _, u := range unbuilt {
		n := byArea[u.Area]
		if n == 0 || (u.Area == "ui" && captured) {
			continue
		}
		out = append(out, findings.Unknown{
			Substrate: "redline/" + u.Area,
			Message:   fmt.Sprintf("%d file(s) in this change fall under the %s pane, which examined none of them", n, u.Area),
			Reason:    u.Detail,
		})
	}
	return out
}

// loadScreenshots reads the folder the caller named, if any, onto the result.
// It reports whether at least one route has a picture. A folder that cannot be read is an
// unknown on the report and not a failed run: the rest of the review does not
// depend on it, and the ui gap is then still said.
func loadScreenshots(opts Options, res *Result) bool {
	if opts.Screenshots == "" {
		return false
	}
	set, err := screenshots.Load(opts.Screenshots)
	if err != nil {
		opts.say("screenshots not used: %v", err)
		res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
			Substrate: "redline/ui",
			Message:   "the screenshots folder could not be read, so no route was captured",
			Reason:    err.Error(),
		})
		return false
	}
	res.Screenshots = set
	for _, r := range set.Routes {
		res.Report.Captures = append(res.Report.Captures, findings.Capture{
			Route: r.Name(), Viewport: r.Viewport,
			Before: len(r.Before) > 0, After: len(r.After) > 0,
			ConsoleErrors: r.ConsoleErrors, FailedRequests: r.FailedRequests,
		})
	}
	for _, why := range set.Skipped {
		res.Report.Unknowns = append(res.Report.Unknowns, findings.Unknown{
			Substrate: "redline/ui",
			Message:   "a screenshot was left out of the report",
			Reason:    why,
		})
	}
	opts.say("screenshots: %d route(s), %d console error(s) and failed request(s)", len(set.Routes), set.Errors())
	for _, r := range set.Routes {
		if len(r.Before) > 0 || len(r.After) > 0 {
			return true
		}
	}
	return false
}

// coverage reports how much of the change at least one pane examined.
func coverage(changed []string, examined map[string]bool) findings.Coverage {
	c := findings.Coverage{ChangedFiles: len(changed), ExaminedFiles: len(examined)}
	for _, path := range changed {
		if !examined[path] {
			c.Unexamined = append(c.Unexamined, path)
		}
	}
	return c
}

// ReapplyReview swaps the reviewer's own findings on a loaded session for a
// fresh review, so the report can be re-rendered without observing the change
// again.
//
// The reviewer's findings are removed by source and substrate rather than
// merged: re-running a review produces a new set, and appending would leave
// the previous run's remarks on the page forever. Every pane's finding is
// untouched, and so are the verdicts, which live in review.json and belong to
// whoever wrote them.
func ReapplyReview(res *Result, rev *findings.Review) {
	kept := res.Report.Findings[:0:0]
	for _, f := range res.Report.Findings {
		if f.Source == findings.SourceLLM && f.Substrate == reviewSubstrate {
			continue
		}
		kept = append(kept, f)
	}
	res.Report.Findings = kept
	res.Report.Agent = nil
	// The review-scoped notes a prior run left describe a review that is about
	// to be replaced: a stale file, one that could not be read, or a ruling
	// that broke. Applying a review now settles all of them, so they are
	// dropped and re-derived from the review actually going on the page.
	res.Report.Unknowns = dropReviewUnknowns(res.Report.Unknowns)
	if rev != nil {
		res.Report.Findings = append(res.Report.Findings, rev.CommentFindings()...)
		if rev.Overview != "" || len(rev.Files) > 0 || rev.HeldBack != nil {
			res.Report.Agent = &findings.AgentReview{Overview: rev.Overview, Recap: rev.Recap,
				RecapSince: rev.RecapSince, RecapFiles: rev.RecapFiles, Files: rev.Files, Note: rev.Note,
				HeldBack: rev.HeldBack}
		}
		if u, ok := reviewVerifyUnknown(rev); ok {
			res.Report.Unknowns = append(res.Report.Unknowns, u)
		}
		if u, ok := reviewIncompleteUnknown(rev); ok {
			res.Report.Unknowns = append(res.Report.Unknowns, u)
		}
	}
	res.Report.Finalize()
	if rev != nil {
		res.Report.MergeVerdicts(rev.Verdicts)
		mergeMutationVerdicts(res.Report.Mutation, rev.MutationVerdicts)
	}
	findings.Sort(res.Report.Findings)
}

// reviewSubstrate is the name every finding that came from a reviewer rather
// than a pane carries.
const reviewSubstrate = "redline/review"

// reviewVerifyUnknown names a checking pass that ran and could not be read, so
// the reviewer's findings sit on the page unchecked. The signal rides in
// review.json because the reader that renders it is often a later run with no
// access to the command that wrote the review.
func reviewVerifyUnknown(rev *findings.Review) (findings.Unknown, bool) {
	if rev == nil || strings.TrimSpace(rev.VerifyFailed) == "" {
		return findings.Unknown{}, false
	}
	return findings.Unknown{
		Substrate: reviewSubstrate,
		Message: "the checking pass did not complete, so the findings below are " +
			"as the review wrote them and none of them was checked",
		Reason: rev.VerifyFailed,
	}, true
}

// reviewIncompleteUnknown turns a review whose passes stopped early into an
// unknown on the report: the comments shown may not be all there were.
func reviewIncompleteUnknown(rev *findings.Review) (findings.Unknown, bool) {
	if rev == nil || len(rev.Incomplete) == 0 {
		return findings.Unknown{}, false
	}
	return findings.Unknown{
		Substrate: reviewSubstrate,
		Message: "part of the review stopped before the reviewer said it was done, so " +
			"the comments and file lines below may be incomplete",
		Reason: strings.Join(rev.Incomplete, "; "),
	}, true
}

// dropReviewUnknowns removes the review-merge notes a prior run recorded, so a
// re-applied review does not leave the page calling the review stale or
// unmerged beside its own findings. Only this substrate's notes are review
// state; every pane's stays.
func dropReviewUnknowns(us []findings.Unknown) []findings.Unknown {
	kept := us[:0:0]
	for _, u := range us {
		if u.Substrate == reviewSubstrate {
			continue
		}
		kept = append(kept, u)
	}
	return kept
}

// priorReview reads the threads Redline already left on this pull request.
//
// Only for a PR target: nowhere else is there a conversation to have had. A
// working tree has no threads, and a commit or a branch has none either, so
// the absence there is not worth a word.
//
// A read that fails is named rather than swallowed. A review that could not
// see what the author already answered is a review about to repeat it, and
// that is the failure this whole path exists to prevent, so the reader has to
// be able to tell it happened.
func priorReview(rep *findings.Report, tgt *target.Target, absent []string) ([]feedback.Thread, []string) {
	if tgt == nil || tgt.Kind != target.KindPR || tgt.PR == nil {
		return nil, absent
	}
	if tgt.PR.FromSnapshot {
		// Nothing here may call gh. A snapshot without threads is an absence the
		// reader is told about, like a read that failed.
		var err error
		if len(tgt.PR.Threads) == 0 {
			err = errors.New("the snapshot carries no review threads")
		} else if threads, perr := feedback.Parse(tgt.PR.Threads); perr == nil {
			return threads, absent
		} else {
			err = fmt.Errorf("the snapshot's review threads: %w", perr)
		}
		absent = append(absent, fmt.Sprintf("prior review (context): %v", err))
		rep.Unknowns = append(rep.Unknowns, findings.Unknown{
			Substrate: "redline/context",
			Message: "what this pull request already heard could not be read, so the review " +
				"may repeat a finding its author has already answered",
			Reason: err.Error(),
		})
		return nil, absent
	}
	owner, name, err := tgt.PR.OwnerRepo()
	if err == nil {
		var threads []feedback.Thread
		threads, err = feedback.Resolve(owner, name, tgt.PR.Number)
		if err == nil {
			return threads, absent
		}
	}
	absent = append(absent, fmt.Sprintf("prior review (context): %v", err))
	rep.Unknowns = append(rep.Unknowns, findings.Unknown{
		Substrate: "redline/context",
		Message: "what this pull request already heard could not be read, so the review " +
			"may repeat a finding its author has already answered",
		Reason: err.Error(),
	})
	return nil, absent
}
