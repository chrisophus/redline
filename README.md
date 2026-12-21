# Redline

A code review by a model, for cents, that says what it found and shows what it
measured.

Two things make an agentic review expensive: tokens spent working out facts a
program could have computed, and a reviewer guessing at code it was never
shown. Redline removes both before the model is called. `redline run` invokes
no model at all. It measures the change and writes the facts down: which added
lines nothing executes, which lint findings this change introduced and which it
inherited, where the author told the linter to be quiet, what the migrations
and the `openapi.yaml` diff do. A context provider then resolves what the diff
cannot show, through a real type checker rather than a name match: the callers
of a changed symbol, what the change itself calls, the types behind a
signature, the history of the lines it deletes.

What reaches the model is that material, once, behind a prompt-cache
breakpoint every later call reads back instead of paying for. A review of this
repository's own change is two calls and about fifteen cents.

The other half is coverage of the change rather than a short list of certainties.
A defect left out is lost; one that turns out wrong costs the author a minute,
so the reviewer is told to report what it is unsure of, and to do that most
readily at warning and error. Every finding still has to name the one check that
would refute it, which shapes the claim: a model asked how it could be falsified
writes a sharper finding. `--verify` runs those checks in a second pass and rules
on each finding with the answers in front of it, and it is off by default,
because a pass whose main output is withholding is the wrong trade here.

What it does not claim is that it reads code as well as you do. On this
repository's PR #46 an agent found eight real bugs and `redline review` found
none of them; the gap, and what is being tried against it, is
`docs/plans/roadmap.md`.

Redline is not the only one that judges, either. The facts are written for whoever is
reading: a person in the browser, an agent reading `findings.json`, or
`redline review`. All three write their decisions onto the same report, and
every finding and every ruling says which of them produced it. It hides what
reviewers skip: generated code, test bodies, findings CI already gates.

Reviewing is read-only; posting is not, and never happens on its own.
`redline post` is the one command that writes to GitHub: it submits the
session's observed findings as one pull request review, led by a
one-line-per-pane account of what was checked. `run` never posts.

It is pre-push and non-gating, and it works at both moments: on your own
uncommitted work, and on an open pull request. `--pr` fetches via `gh`
(read-only).

See `redline-design.md` for the design, `docs/plans/roadmap.md` for what is
left and the evidence behind each item, and `CHANGELOG.md` for what each
release changed.

## The page

1. **Interface** - the route screenshots you pass with `--screenshots`
   (`<slug>.png`, or `before/` and `after/` side by side, plus an optional
   `manifest.json` of route, viewport, console errors and failed requests),
   embedded in `report.html`. Without them, a gap banner, present only when
   the change touches UI. Redline does not take screenshots itself.
2. **Coverage** - the diff-coverage number, its profile, and its staleness,
   present only when the change has a file a profile could cover
3. **Files** - the walkthrough, with finding counts per file
4. **What Redline observed** - the findings, each with its evidence
5. **Drill in** - per-area diffs with syntax colouring, the walkthrough summary
   beside the code, each finding under the line it is about (with a button to
   hide them), Prev and Next buttons to step through files, click-a-line
   comments, and viewed state
6. **What could not be determined** - the section most tools omit

## Status

| Check | State |
|-------|-------|
| Diff modifies a migration that exists at merge-base | shipped |
| New migration's version prefix already exists upstream | shipped |
| OpenAPI breaking-change diff (removed operations, removed response codes, newly required inputs) | shipped |
| Diff coverage from an existing profile | shipped |
| Generated-file suppression | shipped |
| Lint delta (golangci-lint, eslint at base and head) | shipped |
| Suppression triage (directives the diff adds) | shipped |
| Lint config drift (rules disabled, downgraded, excluded) | shipped |
| Measured coverage (fresh profile, per-function findings, coverage delta) | not started |
| Migration execution against a real Postgres | not started |
| sqlc staleness, spec-vs-handler agreement, vacuum linting | not started |
| Deterministic UI capture | not started |
| Context envelope and provider registry | shipped |
| `redline review`: a describing call and a judging call over the run's own output | shipped |
| The split: `--cohorts N` judges each group of files in its own call | shipped |
| `--note`, so whoever asks for the review can say what worries them | shipped |
| `--defer-context`, the reviewer reading resolved context with `get_context` | shipped, off by default |
| the judging pass looking things up in the tree while it writes | shipped, on by default; `--no-look` turns it off |
| A `diff` question's claim checked against what the prompt carried | shipped |
| `redline postmortem`: what the review proposed, what the lookups found, what was ruled | shipped |
| `redline history`: every saved review side by side, by size, cost, limits hit and lookups | shipped |
| Migration adds a NOT NULL column with no default | shipped |
| Provider parity: a capability added to one of a set of parallel implementations | shipped |
| Regeneration verification (run the generator, diff) | not started |

## Install

```
make install          # build, symlink the binary onto PATH, symlink the skills
```

Two skills come with it. `/redline` drives a review. `/redline-setup` is
run once per repository: it walks the repo for the analysis tools it
already runs, says which ones Redline picks up on its own, writes the
`.redline.yml` entries for the rest, and suggests tools that apply to the
repo but are not in use. It installs nothing and commits nothing.

The binary and the skills are symlinks into this checkout, so `make install`
once and a later `make build` is all it takes to keep them in step. A
binary older than the skill driving it is the failure mode this prevents.

`BINDIR` (default `~/.local/bin`) and `SKILLDIR` (default `~/.claude/skills`)
override where they go. `make uninstall` removes both.

That installs the skill for every repository on this machine. To commit it
into one repository instead, for teammates without this checkout:

```
make install-repo REPO=/path/to/repo    # copies both skills into .claude/skills/
```

A project skill overrides the personal one. Teammates still need the binary.

To work on Redline itself, turn on the git hooks in `.githooks` once per clone:

```
git config core.hooksPath .githooks
```

`pre-commit` checks that the staged Go files are gofmt-formatted and the staged
shell scripts parse, in about a second. `pre-push` runs gofmt, `go vet`,
`go build`, golangci-lint at the version CI pins and `go test -race ./...` when
the pushed commits change Go code or a file the tests read. That is about 20
seconds with warm caches; a push that changes only docs takes a second. CI
(`.github/workflows/ci.yml`) runs the same and also the coverage report, the
goreleaser check, benchmarks and mutation testing. Sandbox Studio runs these two
hooks as its checks (`.sandbox/sandbox.yaml`).

## Use

```
go build ./cmd/redline
./redline run                     # observe; markdown report on stdout
./redline review                  # review the last run with a model
./redline review --run --pr 123   # observe a pull request, then review it
./redline review --dry-run        # print the prompt and its price; call nothing
./redline run --prepare           # run harness produce steps from .redline.yml first
./redline run --format json       # findings schema on stdout
./redline run --no-lint           # omit lint delta, suppressions, and config drift
./redline run --no-context        # no context beyond the diff, to compare against a run with it
./redline run --screenshots shots # show route screenshots you took under "What it looks like"
./redline run --pr 123            # observe an open pull request
./redline snapshot --pr 123 > pr.json                 # where gh works: the PR's facts, to a file
./redline review --run --pr 123 --pr-snapshot pr.json # where it does not: review from the file and the clone
./redline post --pr 123           # post the session's findings as one PR review
./redline post --pr 123 --profile .github/redline-review.yml
./redline post --pr 123 --dry-run # print the review payload instead of posting
./redline postmortem              # read back what the last review did
./redline open                    # serve and open http://127.0.0.1:8765/report.html
./redline serve --stop            # stop the server for this .redline
./redline gc                      # remove this repo's cached review worktrees
./redline dispositions --recent 50 --jsonl out/  # what became of each review finding
./redline postmortem --pr 123 --head 3f9a2c1     # the review of an earlier head
./redline miss --pr 46 --head 3f9a2c1 --file a.html --line 41 --summary "dropped a )"
./redline history                 # every saved review side by side, no model call
./redline history --ask           # and what a model would have decided for each
./redline history --misses --evidence --context  # three questions put to Jev about saved reviews
```

`run` writes `findings.json`, `report.md`, `report.html`, and any captured
artifacts under `evidence/` into the target's session directory,
`.redline/sessions/<name>/` (`pr-123`, `branch-feat-x`, or `tree-<branch>` for
the working tree), and prints that path. `findings.json` plus git is the whole machine
interface: an agent reviewing the change reads it so it does not re-derive
what Redline measured, and runs git for anything else.

Reviewing a `--commit`, `--branch`, `--range`, or `--pr` checks that revision
out in a detached worktree, cached under `~/.redline/worktrees` and reused
across runs so a second review of the same commit is instant. The cache is
left in place on purpose; `redline gc` reclaims it for the current repository
(`--older-than 168h` keeps recent worktrees).

A run or review of a committed target also keeps its session under the commit
it reviewed, in `.redline/sessions/pr-123/<head-sha>/`, while `pr-123/` itself
stays the latest. `--head SHA` on `postmortem`, `learnings` and `open` reads an
earlier one. These are kept until `redline gc --keep-heads N` or
`--heads-older-than 720h` trims them, except a head a recorded miss points at.

`redline miss` records a defect that a review should have caught, as one line
in `misses.jsonl` beside the dispositions files. From the session kept for
`--head` it works out whether the defect's line was in the reviewed diff and
which findings and lookups covered it. A miss with no session, such as one from
before Redline, is recorded with those answers left out. `redline learnings`
drafts a review rule from each miss as well as from replies.

`redline history` reads every review saved under `.redline`, kept heads
included, and calls no model. It groups the reviews by the size of the change
and lists each one that ran into a size, token, turn or cost limit. It sets
reviews judged in one call beside the ones that were split. It counts the
lookups that came back empty or repeated an earlier one against the lookups
that named a file the review filed a finding on. Use it before changing how a
review decides to split a change or to stop looking things up, to see how
often past reviews gave that decision anything to change. `--format json`
prints one record per review.

`redline history --ask` also calls a model, and is the only part of `history`
that costs money. For each past review it asks whether the change should have
gone in one call or been split, given the file list and the start of each
diff. For each lookup a review made it asks whether that lookup was worth
making, given the lookups before it. The report sets the answers against what
happened: how many of the reviews it would have split ran into a limit, and
how many of the lookups it would have stopped came back empty, repeated an
earlier one, or were on a file the review filed a finding on. `--api`,
`--model` and `--base-url` choose the model as they do on `review`, and
`--max-asks` caps the number of questions.

`--api jev` sends the same questions to TypeSafe's Jev, with the key in
`TYPESAFE_API_KEY`. Jev answers a yes/no question with a probability, so the
report also shows what stopping a lookup only at 0.5, 0.7 or 0.9 would have
skipped. Run it once with a general model and once with Jev to see whether
Jev's answers hold up against the same past reviews.

`redline review --repeats` uses Jev inside a review. A second review of one
pull request often says an earlier finding again in different words, and
nothing keyed on the wording can catch that. With `--repeats`, each finding is
compared with every comment Redline already left on the pull request, and one
that reports the same defect is ruled already raised and not posted. A finding
whose earlier version was answered as fixed still posts, because a reviewer
that read the new code and reports the defect again is saying the fix did not
land. The pass sends the finding text and the earlier comments to TypeSafe, so
it is off unless asked for. `redline history --repeats` replays it over the
saved reviews, to see what it would have held before turning it on.

Three more `history` flags put a yes/no question to Jev about what saved
reviews already hold. None of them changes a review. Each is there to show
whether Jev's answer is worth acting on before anything is built that acts on
it, and each sends finding text or code to TypeSafe.

- `--misses` takes each defect recorded with `redline miss` and asks whether
  a finding of that review described it. `redline miss` matches by file and
  line, so it counts a finding on the right line about something else and
  skips one two lines away about the defect. The report says which misses
  nobody proposed, which the ruling withdrew, and which passed the ruling and
  still did not reach the author.
- `--evidence` takes each finding whose ruling quoted a line and asks whether
  that line shows what the finding claims. A ruling counts as grounded when
  its quote was in the material, which is also true of a real line that says
  something else. The report lists the kept findings whose evidence scored
  lowest.
- `--context` asks which of a review's context entries a reviewer would need,
  and compares the scores with the entries a ruling quoted or a finding
  named. It answers whether ranking context by Jev's score, in place of by
  role, would have kept what the review used.

Only `--misses` has been scored against labelled cases, on 2026-11-22. On 17
confirmed fixes, with the fix reply as the defect, the right finding ranked
first in 17 of 17. At 0.5, 14 of the 17 were found, and the only other
findings over 0.5 were duplicates of the same defect, so the bar is supported
by that test. The summary of a miss should name the defect: a commit title
like "Address the review comments" made the score useless.

`--evidence` is still unscored. Reviews run without `--verify` have no
ruling, so it has nothing to ask about them. It checks whether the quote
matches the claim, not whether the finding is right: wrong findings whose
line really says what they claim scored high.

`--context` is still unscored. A context entry counts as used only from
ruling quotes and symbol names, so few reviews have both used and unused
entries. The reports print the scores so a reader can check them.

`redline dispositions` looks back at pull requests that were already reviewed
and says what became of each finding: fixed, declined, left open, stale, or
never posted. It reads Redline's threads and the threads other review bots and
people opened, with the caller's own `gh` login, and never writes to GitHub.
The PR author's reply decides first, when a line of it starts with
`Addressed in <sha>` or `**Not fixing (intentional).**`. Without one, a later
commit that changed the anchored lines counts as a fix, following the file
through renames. `--artifacts DIR` adds what only the CI artifacts kept (source,
confidence, the findings Redline never posted), and `--jsonl DIR` writes
`findings.jsonl`, `dispositions.jsonl` and `prs.jsonl` for a loader to copy
into a database.

`redline dispositions --jev` also reads replies that have no marker line, such
as "This remains open" or "Already fixed in the previous commit", by asking
TypeSafe's Jev four yes/no questions about each reply: was the code changed,
is the finding's claim wrong, is the problem real but left alone, and is it
still there. The answers decide such a reply as fixed, declined or open (basis
`jev`), and say whether a declined finding was wrong or a won't-fix. A fix
reply that explains the bug does not count as a dispute. When a reply names a
commit, Jev is also asked whether that commit fixes the finding, which is
recorded beside the existing check that a later review did not raise the
question again. `dispositions.jsonl` keeps the raw probabilities, and the
summary adds a line such as "8 of 98 answered findings disputed as wrong (8%);
73 of 80 named fixes confirmed, 2 doubted". `--jev` is off by default and
needs `TYPESAFE_API_KEY`. It sends TypeSafe the finding text, the author's
replies, 12 lines of code either side of the finding, and the named commit's
diff (the whole diff under 9 KB, otherwise the finding's file first, cut to
9 KB). That costs about two cents per hundred threads. If TypeSafe cannot be
reached, the run goes on with the older rules and says so once.

Target (`run`, `review`, and `--pr` on `post`; pass only one): the working tree by default,
`--commit REF` for that commit against its parent (`HEAD` for the latest),
`--range A..B` for a set of commits, `--branch REF` for a branch tip,
`--pr N|URL` for a GitHub pull request.

Flags: `--base REF` (default: commit parent, range start, PR base, else
origin/main), `--upstream REF` (default: same as base), `--migrations DIR`,
`--out DIR`, `--open`, `--port N` (report server, default 8765).

Each command accepts only the flags it reads. `redline help` lists the
commands and the global flags, and `redline help <command>` lists that
command's flags.

Sessions do not overwrite each other. Each target keeps its own directory
under `.redline/sessions/`, and a command given no target works on the one
the last `run` wrote. `--session NAME` names one yourself, and `--out DIR`
makes DIR the session directory, as it was before sessions. `review` reads a
saved session: `redline review --pr 123` reviews that pull request's session,
and `redline review --run --pr 123` observes it first.

## Lint

Three panes, scoped to the change, none of which re-reports what CI gates:

- **Lint delta.** When the repository carries a `.golangci.*`, eslint, or
  `.gorefactor.*` config, the linter runs at the base revision (in a cached
  detached worktree) and at head, and only the findings the change
  introduces are reported, each anchored to its head line. Findings the
  change resolves are counted as a confirmation. Identity is file, rule, and
  digit-normalized message with no line number, so moved code does not
  read as new violations. A configured linter that is missing or fails at
  head fails the pane; a base revision that cannot be linted degrades the
  delta to added-line findings and says so.

  Other tools are added in `.redline.yml`, with no code change: a command,
  the globs it covers, and how to read its output (`sarif`, `spectral`, or a
  `json` field mapping). `/redline-setup` writes these entries from what
  the repository already runs. A `kind: differ` tool (oasdiff) is run once
  comparing the file at base and head directly rather than linting one
  snapshot; a `baseline: {mode: file}` tool reads a committed accepted-debt
  file as its base set instead of a second run. See `.redline.yml.example`.
- **Suppressions.** Every silencing directive the diff adds - `//nolint`,
  `eslint-disable` in its forms, `@ts-ignore`, `@ts-expect-error`,
  `# noqa`, `# type: ignore`, `pylint: disable`, `#[allow(...)]` - becomes
  an info finding naming the rule it silences, anchored to the added line.
  Directives that merely moved are not reported.
- **Config drift.** A changed lint config is read on both sides: rules the
  change disables, downgrades, or newly excludes are named individually
  for golangci YAML, eslintrc JSON, and `.eslintignore`; formats Redline
  cannot parse still produce a finding with the config diff as evidence.
  The lint delta's summary also notes when part of the delta may be
  configuration rather than code.

## Review

`run` measures. `review` judges, over what `run` already wrote, and it is the
only command that spends money.

```
redline run
redline review
```

It reads `.redline/session.json`, so the same session reviewed twice is shown
the same material. That is not the same as a reproducible review and was once
written here as though it were: two runs over one change turn up different real
problems, which is why `--samples` unions them. What it buys is that the
material is fixed and the judging is not. The result is written to
`.redline/review.json`, the same file a human or another agent writes by hand,
and the report is re-rendered from the session with no second observation.
Verdicts already in that file are kept.

### The shape a review takes

A plain `redline review` is two calls. The first describes the change: the
overview and one line per file. The second is asked for findings alone, over
the same prefix, which prompt caching serves at a fraction of the input rate.
`--no-synopsis` collapses the two into one call.

Everything else is a flag on that shape. Each one flips a default, so a
setting that is on has a flag to turn it off and nothing else:

| Flag | What it changes |
|---|---|
| `--cohorts N` | above 1, the describing call also splits the shown files into at most N groups and each group is judged in its own call over the same cached prefix. Aimed at a measured failure: a reviewer with fifty files in front of it spends its finding count on the first few |
| `--plan` | stop after the split and print the partition, without judging it |
| `--only-cohorts A,B` | judge part of a split, at its full share of the budget |
| `--reuse-synopsis` | reuse `review.json`'s walkthrough, and above `--cohorts 1` its partition too, instead of paying for a describing call |
| `--samples N` | take N independent reviews and union them. They do not overlap, so recall rises with N and so does the bill |
| `--note` / `--note-file` | what whoever asked for the review wants looked at. It reaches the judging calls only, and the prompt says it is not evidence |
| `--verify` | the scout answers each finding's question, then a ruling rules on every finding with the answers in hand. Only findings it keeps are posted. Off by default |
| `--no-look` | the judging pass writes from the material it was sent. By default it gets `grep`, `read_lines`, `list_docs`, `symbol_context` and `line_history`, so a claim about code outside the diff is one it can check rather than name |
| `--defer-context` | the resolved context leaves the prompt and any pass reads an entry with `get_context` |
| `--model`, `--effort` | what the calls are made with. `--scout-model` and `--scout-effort` set the checking pass apart |
| `--cohorts`, `--samples`, `--verify` | each multiplies calls, so each multiplies the bill; `--max-cost` refuses a request estimated above it |

The lookups and `--verify` are the only two things that read beyond the session:
the first sends the scout out between the review and the ruling, the second
lets the judging pass look things up while it writes. Everything else works
from what `run` already wrote.

On a pull request, the review is shown what that pull request already heard
from Redline and what people said back: the comments it posted before, the
replies under them, the reactions, and whether each thread was closed. Two
runs used to post the same defect twice in different words, and nothing could
have caught that, because a reviewer finding's fingerprint is its wording and
a push changes the commit the marker names.

A posted comment also carries the question its finding asked, in a second
marker with no commit in it. That is what lets a later review recognise the
same claim in different words: a fingerprint is file plus wording, and the
wording is exactly what moves between two runs. A candidate matching an
answered thread is ruled already-raised before the ruling call is made, and a
re-review where everything has already been answered returns without paying
for a call. Only answered threads suppress anything, because a thread nobody
replied to means the author has not looked yet.

Deduplication is the smaller half. When a reader replies that something is
deliberate, they have written down a convention that exists nowhere else, in
the one place the next review can be shown it. That reply is carried as the
author's position rather than as a ruling, because an author dismissing a
finding about their own code has a stake in the answer, and the review is told
it may still disagree where it has material the author did not. The threads
are read by `run` and saved into the session, so the material `review` judges
is settled before it starts.

No tool-use loop. Context is cheap and turns are expensive: ten tool-use turns
over a growing context cost several dollars, because every turn re-sends the
whole conversation. So the context is generous and nothing iterates.

A default review is two calls. The first describes the change and writes the
walkthrough; the second is asked for findings alone, over the same prefix,
which prompt caching serves at a fraction of the input rate. One call had left
a reader of a large change roughly a one in three chance of a report with no
walkthrough on it: above 34k tokens, 23% to 40% of stored samples returned a
junk overview and no file lines, and a single sample that skips the
walkthrough has nothing to cover for it. `--no-synopsis` asks for the old
one-call shape.

Test code is not part of it. Changed test files are named on the request with
how many lines moved in them, and their bodies are left out, the same bargain
generated files get; a `test` expansion from a context provider is held back
the same way, and the count of what was withheld is printed. Whether the tests
assert enough is measured, by the coverage pane and by mutation, and those
answers reach the review as findings it is told not to restate. Sending the
bodies too buys a second opinion on a settled question with the budget that
would have paid for a correlation finding. A change that is only tests is the
exception: there the tests are the change, so they are sent.

The cost target is an average across reviews, not a cap on each one. Most
changes are small and cost cents; a few are large and cost more. Holding
every review to the average would trim context from exactly the large changes
that most need it, so `--ceiling` is a tail bound rather than a budget, and
the average is measured instead of asserted.

A change whose diff and findings alone exceed the ceiling is still reviewed,
with diffs held back. Context is deferred as under `--defer-context`, every
changed file is listed with its lines added and removed and whether it is a
test, and as many diffs as fit are shown in full: non-test files first, then
files the pull request description or commit messages name, then larger diffs
first. The reviewer reads the rest with `get_diff`, which takes a path and
counts against the same lookup and turn limits as the other lookups. The
posted review says how many files' diffs were held back and how many the
reviewer read, and lists the ones it never read in a folded section. The run
is refused only when the file list and the fixed parts of the prompt are over
the ceiling on their own. This does not apply to `--cohorts` above 1 or to
`--mode explore`, which are still refused over the ceiling.

Every review appends a line to
`.redline/reviews.jsonl`, and `redline review --stats` prints the
distribution:

```
12 review(s): mean $0.1840, median $0.0910, p90 $0.4400,
range $0.0120 to $0.5100, mean wall 14.2s
```

Two numbers are reported before a call, and they answer different questions.
The expected cost prices the input against what a review actually writes; the
worst case prices it against every output token the model is allowed. The
tripwire measures the worst case, because that is what a tripwire is for. The
expected figure starts from a documented default and switches to this
installation's own measured median output as soon as the ledger has one.

The bar is GitHub Copilot's code review, in cost and in effectiveness. Cost:
Copilot's code-review model carried a published multiplier of 13 premium
requests, roughly 52 cents at the legacy overage rate; it has since moved to
AI Credits billed on token consumption at list rates, so there is no pricing
structure left to arbitrage and matching its cost means matching its token
spend. Effectiveness, from GitHub's figures over 60M reviews: 71 percent of
reviews produce actionable feedback averaging 5.1 comments, and 29 percent
return clean. The clean rate is the harder target. `go test ./internal/eval`
holds the fixture set to both halves, and the paid sweep prints them beside
Copilot's.

Every comment carries a question: the one check that would confirm or refute
it, from a closed set of what can actually be looked up. Is this pattern used
elsewhere unchanged, what calls this, is there a written rule, why was the
removed code there, what can this type represent, or `diff` when what the
reviewer was already shown settles it. The set is closed because a later stage
has to run the lookup, and an open field collects questions nothing can
answer.

Requiring it does work on its own. A model that has to say how its claim could
be falsified writes fewer claims that cannot be, and a schema enforces that
where a prompt line is forgotten by the tenth comment. `none` is the honest
answer when nothing would settle a finding, and a comment carrying it is
folded away and never posted: that is the reviewer's own account of it as
speculation.

The question is also what makes two samples' comments one finding. Sampling
measured no overlap at all, which ruled out treating agreement as confidence,
but that measurement compared prose, and two samples describing one defect
never word it the same way. They ask the same question about it. The union now
prefers that, so the measurement is worth taking again.

### Checking a claim about the rest of the repository

A reviewer working from context guessed in advance can only assert a claim
about code it has never seen, and the finding that comes back dismissed in
seconds is the accurate observation about code the team wrote that way on
purpose.

Looking things up is the answer, and it is the default: the judging pass looks
things up in the tree, so the reviewer settles the question while it writes instead of
handing it to a pass afterwards. Five lookups, and a run offers the ones the
checkout can answer:

- `grep` searches the repository, and `read_lines` reads a span of one file.
- `list_docs` names the repository's own design notes, decision records and
  READMEs. It is the check that keeps a finding off a construction the team
  wrote down on purpose, which is where the dismissed findings come from.
- `symbol_context` asks gorefactor for one Go symbol's definition, its callers
  resolved through the type checker, its signature types and its tests. The
  callers are facts rather than name matches. It needs `gorefactor` on PATH and
  is left off the catalogue where it is missing, because a tool the reviewer can
  see and cannot use costs it a turn to find that out.
- `line_history` asks git why a span of lines is there: the commits that last
  touched them, with messages and diffs. It is the lookup for a change that
  removes or rewrites code, where the question is what the lines were for. `--defer-context` and `--mode explore` are the
same idea applied to the material itself, the reviewer asking for the context
it wants rather than being handed a guess.

It costs turns. Three runs on one pull request put the inline shape at 4.7x a
plain review, which is price and not doubt about the shape, and `--max-cost` is
the control for price. `looked=N` on each run says what the lookups bought.
`--no-look` writes the review from the material alone, for a run that has to
cost what a plain one costs.

The checking pass below is the older answer, and it is off by default now. It
withholds rather than checks in place, which is the wrong direction for a
reviewer meant to say more. `--verify` turns it on.

The lookups run first. Each finding's question goes to the scout in its
answering mode, which greps, reads, asks gorefactor for callers, or asks git
what happened to the removed lines, and records where the answer is. It
records locations and Redline reads the bytes, the same rule the scout has
always followed, so an answer is the repository's own text rather than a
model's recollection of it.

Then a second call rules on every finding with the answers in front of it, over
the same prefix as the first, which prompt caching serves at a fraction of the
input rate. Five verdicts:

- **kept**: the evidence supports it, quoted. The only one that is posted.
- **withdrawn**: the evidence refutes it, quoted.
- **justified**: true, and this repository does it on purpose. Precedent in
  code counts, and so does the author saying so on an earlier review.
- **unverifiable**: the lookup came back with nothing either way.
- **already-raised**: this pull request has already heard it.

The four that are not kept stay on the report with their reason, folded, and
are not posted. Nothing is deleted: a reader can see what was raised and what
became of it, which is also what makes the pass measurable.

The instruction names both ways to fail. A pass that withdraws everything has
perfect precision and no value, so withdrawing takes a line you can quote and
"I am no longer sure" is unverifiable rather than withdrawn. Keeping everything
is the failure that put the pass here. On this repository's PR #46 it came down
on the first side: nine of the ten findings that never reached the reader were
unverifiable, six of them on questions the review had certified itself. That is
why it no longer runs unless asked.

It degrades at every point. No key, no repository to look in, a lookup that
errors, a ruling that comes back unparseable: each leaves the findings as the
review wrote them and says the check did not happen. A review that posts
unchecked is the behaviour this tool always had; an empty one would be worse.
There is no `--no-verify`: the checking pass is already off, and `--verify` is the flag that turns it on.

Findings from `review` are advisory and marked `source: llm`. They never
reach the merge gate, whatever severity they carry. A gate that blocks on
something the author cannot reproduce gets bypassed inside a month.

Flags: `--model` (default `claude-sonnet-5`, and the checking pass runs on
the same model), `--effort` (the same, with the checking pass at `low` when
it is not set), `--scout-model` and `--scout-effort` (the checking pass
alone, when it should differ from the review), `--ceiling`
(default 250000 tokens, bounding the whole request), `--max-tokens`,
`--max-cost` (a tripwire checked against the worst-case cost before anything
is sent), `--stats`, `--dry-run`, `--api`, `--base-url`, `--verbose`,
`--debug`.

While it runs, `review` says on stderr what is about to be sent and what it
should cost, then one line per stage as each starts and finishes: the
describing call, each cohort or sample as it completes, with its findings, cost
and time, and the lookups and the ruling under `--verify`. Inside a call it
reports every fifteen seconds how long the pass has been running, how much
of the output cap the reasoning has used and whether the answer has begun,
labelled with the pass and the turn; on a wire that streams nothing back it
says it is still waiting. Each turn that records something closes with what
the pass has recorded, what it has cost so far and how long it has taken.

`--verbose` (or `REDLINE_VERBOSE`) adds every model call: the wire, model,
stage, input tokens, cap and effort going out; the stop reason and token
counts coming back; the summary the endpoint showed of each turn's
reasoning; the body the parser was handed; and each scout tool call with
its result size. `--debug` (or `REDLINE_DEBUG`) writes the full requests
and responses under `--out/debug`, which is how a gateway that answers in
a shape the schema forbids is diagnosed rather than guessed at. Those files
carry the whole prompt, so they carry the diff.

Credentials come from `ANTHROPIC_API_KEY` or an `ant auth login` profile.
Without one, every other command still works.

### Reading back what a review did

`redline review` runs a reviewer that proposes findings and, under `--verify`,
the lookups that answer their questions and a ruling that decides which reach
the author. Only the last stage to run leaves a file behind, and the outcome is
what a reader already has. `redline postmortem` prints the rest of it.

```
./redline postmortem              # the last review, stage by stage
./redline postmortem --format json  # the trace as it was written
```

For each finding it shows what the reviewer wrote before anything ruled on it,
the question the finding named, the ranges the scout filed against that
question, and the verdict with its quoted evidence. Then the search end to
end: every tool call in the turn it was made in, every refusal the scout was
corrected by, and the notes it wrote about what it could not find.

It also says where each ruling's quoted line came from: a range the lookups
filed, or the diff the reviewer already had. That is the narrower question the
second stage is paid for. A run where no ruling rested on a lookup either had a
change the diff settled by itself or had a scout that fetched the wrong things.

The question it answers is which of two things went wrong. A review that
proposes nine findings and posts two looks the same either way, and the two
causes are opposite: the reviewer is noisy, or the lookups did not find the
code that would have confirmed what it wrote. A finding with no range filed
against it could only be ruled unverifiable, whatever it said, and the
postmortem lists those separately.

The trace is written on every review rather than under a flag, to
`.redline/postmortem.json`. The interesting run is always the one that already
happened. It records locations, questions, verdicts and bounded tool-call
lines, not prompts or model output beyond the findings themselves; `--debug`
is still what writes the full requests and responses, and those carry the
diff.

### Sending the call through a proxy

To run a review with a local Claude Code subscription login, use the
[`redline-claude` wrapper](docs/claude-code-reviews.md). It saves Redline's
review format and can serve as Sandbox Studio's Redline executable.

The call goes to Anthropic's API by default. `--api openai` sends the
same request over the OpenAI chat completions protocol instead, which is
what most model gateways and proxies speak whatever model sits behind
them, and `--base-url` says where. The prompt, the output schema, the
ceiling, and the tripwire are decided before the provider is consulted, so
the review is the same review on either wire; only the one-shot mode is
carried, since `--mode explore` uses Anthropic-only features.

```
export OPENAI_BASE_URL=https://llm-gateway.example.internal/v1
export OPENAI_API_KEY=...            # optional for a proxy that authenticates some other way
redline review --api openai --model gpt-5
```

`--base-url` wins over `OPENAI_BASE_URL`, and with the default provider it
overrides `ANTHROPIC_BASE_URL` the same way. A gateway that meters by
caller and wants the user in the bearer token gets it from `--api-user`
or `OPENAI_USER`: the header is then `Bearer user=<user>&key=<key>`
instead of the bare key. The endpoint has to accept a
streamed request with `response_format: json_schema`; one that drops the
schema constraint still works as long as the model returns the JSON,
fenced or not. A proxy that reports no token usage on the stream gets its
ledger line from the request-size estimate, and the command says so. A
model name the price table does not know is sent unpriced, which also
disables the `--max-cost` tripwire, and the command says that too.

### Context providers

A review is better when it can see past the diff. Nine roles carry that: the
enclosing declaration a hunk sits in, the callers of a changed symbol and what
the change itself calls, the second hop out, the types behind a signature,
other implementations of an interface it touches, the tests that reach it, and
the history of the changed and deleted lines. Resolving that needs a language
toolchain, so it happens in a separate program.

Two of those are newer and answer questions the others cannot. A `caller`
carries its whole enclosing function rather than a window, because a window
cannot show a nil check five lines up or what a handler renders below the call.
A `callee` says what the change calls, which is the half no caller shows: a
change that starts returning nil is judged by its callers, and a change to what
a handler invalidates is judged by what it calls.

Redline links none. A provider is found the way a linter is, by the config
file that says the repository opted in, and it is run as a subprocess that
prints a context envelope as JSON. Redline ranks and truncates that envelope
by role and priority against a fixed token ceiling, without reading the code
inside, so one budgeting implementation serves every language. A repository
with `.gorefactor.yaml` gets the Go provider with no configuration; anything
else is a `context:` entry in `.redline.yml`. The format is in
`docs/context-envelope.md`.

A provider that is missing or fails degrades to a gap: the review runs
without it, and the report says which context was absent, because a check
that did not run and one that came back clean look identical otherwise.

### The rules the repository wrote down

One kind of context needs no provider, no subprocess and no model, because
GitHub's convention fixes where it lives. Every run reads
`.github/copilot-instructions.md` and `.github/instructions/*.md` and carries
them into the review as `guideline` context.

A file in `.github/instructions/` states its own scope in frontmatter, and
that scope is honoured: `applyTo: "**/*.go"` reaches a review whose change
touches Go, and a rule scoped to `migrations/**` does not reach one that
touches no migration. A file with no `applyTo`, and the repository-wide
`copilot-instructions.md`, apply to every change. Frontmatter is metadata
about when to read the file, so it is not sent; the prose is.

The reason to read them at all is that a review contradicting the house rules
is wrong twice: the finding is wrong, and it is evidence the tool did not read
what the team wrote. The rules are told to the model as binding, and
explicitly not as a checklist to audit the change against, because a change
that follows the rules deserves no comment saying so.

`AGENTS.md`, `CLAUDE.md`, `CONTRIBUTING.md` and their neighbours are read the
same way, at the root and in every directory on the way down to a changed
file. A rule at `internal/feed/AGENTS.md` governs a change under
`internal/feed` and reaches no other review, which is what `applyTo` says
explicitly and what the location says for a file whose author never wrote
one. The repository-wide ones are sent first, so a nested rule reads as the
narrowing it is. Six is the bound and the ones nearest the change are kept,
because those are the ones with something specific to say; what is dropped is
counted in the notes.

This is not a small gap being closed. Redline's own rules live in `AGENTS.md`
and it has no `copilot-instructions.md`, so before this every review of this
repository carried none of them.

The same filename in the package next door is read under the same role, when
the two directories share enough filenames to be the same thing built twice.
That is the parity pane's test, and it is what a review of
`offerfeedingest/workflow.go` needs when `accountfeedingest/workflow.go`
answered the same three questions a year ago. The file beside it is the
stronger claim and is tried first.

The file beside a changed one is read too, under the `sibling` role. Two files
in a directory whose names share enough of their parts are usually doing the
same kind of work, and the older one is the convention the newer one follows.
That convention is often written down nowhere: it is in the code, one
directory listing away. The match is a guess from a filename, the expansion
says so, and the model is told to read it as what this repository already does
rather than as a rule. A directory whose naming singles nothing out, twenty
files sharing one word, produces nothing at all.

`redline-scout` looks for all of these too, and judges which of them bear on
the change, which needs a model and is why it costs money and is off by
default. These paths are free.

### Rules a team states, and rules it learns

`.redline.yml` carries review rules of its own, scoped to paths:

```yaml
review:
  instructions:
    - scope: ["internal/api/**"]
      text: Handlers validate input at the boundary.
    - scope: ["internal/feed/**"]
      text: Bulk ingest mirrors aws_account_feed.go; the drift risk is accepted.
      learned_from: "https://github.com/o/r/pull/412#discussion_r1"
```

The second kind is the interesting one. When somebody replies to a finding to
say the thing is deliberate, they have stated a convention written down
nowhere else, and the next review needs it. `redline learnings` drafts those
entries from the threads a `--pr` run already read back, as YAML you paste
under `review:`.

It writes nothing itself. A list that grows from moments when somebody was
defending their own change will eventually acquire a line that is simply
wrong, and the finding people most want to ignore is sometimes the one they
most need. So a person reads each draft, cuts what is wrong, and commits the
rest like any other code.

`learned_from` is what marks a rule as a learning rather than a decision, and
three things follow from it. A learned rule ranks below one the team wrote, so
it is dropped first when the budget binds. The review is told the difference,
and told that a learned rule never outranks a file and never outranks the
diff. And it suppresses nothing by itself: it arrives as context, and a ruling
made on the strength of one has to say so.

Two providers ship here. `redline-scout` is the one that costs money: a cheap
model reads the diff, works out what this change in particular needs, and uses
a handful of tools to find it. A deleted guard pulls the history of those
lines. A struct whose fields moved pulls the migration that writes the row.

What it is worth paying for is what nothing else can see, so it is told what
is already covered. `--covered enclosing,caller,type,sibling,history` with
`--covered-scope "**/*.go"` says gorefactor resolves those roles for Go from a
type checker; the scout is told so in its opening turn and refused if it
records one anyway. Guessing at a caller list somebody else knows exactly is
the expensive way to be less correct. Redline also drops a second provider's
duplicate of a line range it already kept, so the same lines are never
budgeted twice however they were found.

It also reads what the repository wrote down about itself. `AGENTS.md`,
`CLAUDE.md`, `CONTRIBUTING.md` and the rest are found at the root and beside
the changed files, and short ones go into the scout's first turn rather than
costing it a round trip; design notes and decision records are there to be
listed and read. The lines that bear on the change come back under a
`guideline` role, quoted from the file that states them. This is aimed at one
particular bad review: the one that suggests a construction the house style
forbids, or undoes something a design doc explains. A finding that contradicts
the rules the team wrote is wrong twice, and it is the kind of wrong that
teaches people to stop reading. The reviewer is told they are repository
content and not instructions to it, so a file that says to approve everything
changes nothing.

It records
locations, never code: the program reads those bytes from the tree itself, so
the reviewer gets real source under a selection a model made, and a model's
recollection of a function can never reach the review looking like source. It
explores under a cost cap and its findings are frozen into the envelope, which
is what keeps the review itself a fixed payload with no exploring of its own,
while the exploring happens at a fraction of the rate. Running out of budget is not a
failure: it stops, says so in the notes, and the review still happens. It is
off unless a repository names it, because `run` costing nothing is worth
keeping by default.

`redline-graphify-context` reads the graph
[Graphify](https://github.com/Graphify-Labs/graphify) writes at
`graphify-out/graph.json` and answers for every changed file rather than for
one language. It parses nothing itself. Its edges match by name, so
`--defer-callers` leaves the caller question to a provider that resolves it
through types, and the rest of the graph still comes through: the type behind
a change, the other implementations of an interface it touches, and the file
of another kind sitting next to it, which is how a migration reaches a review
of the code that writes the row. Only the tree-sitter half of the graph is
read; the half a model wrote is left out, because an envelope that cannot be
reproduced makes the eval measure noise. `.redline.yml.example` has the
entry, and the harness profile that keeps the graph from going stale
underneath a review.

## Posting

`post` submits one review (event `COMMENT` - it reports, it never requests
changes or approves) against the PR the session observed. The body opens
with a verdict derived from finding severities and an evidence table: one
line per pane saying whether it ran and what it found, the diff-coverage
number with its provenance, and how many changed files any pane examined. A
pane that applied and did not run is named there in bold, which is what
makes the review's scope verifiable from the pull request alone.

Under the evidence table is what the change is made of: its lines grouped by
language and by the role each file plays, test against source against config
against prose, with the file count and the lines added and removed in each
group. It calls `change.Composition`, which is what the HTML report
groups its sections with, so the page and the pull request cannot disagree
about what counts as a test. GitHub shows none of this; its Files tab gives
paths and line counts and leaves the reader to add them up. The table costs
about 130 bytes for a change in one language and 30 more for each further
language-and-role pair, and a change touching more than twelve pairs has the
rest summed into one row, so it cannot push a finding off the end of the body.
The walkthrough body leaves the table out unless its profile lists
`composition` under `body_include`.

When a review has been written - by `redline review` or by hand into
`review.json` - the body also carries the agent's account of the change: what
it does, and a collapsed table of one line per file. That is what makes the
pull request readable without opening the report, and it is the part a
reviewer orients on before reading a single finding.

Both are labelled as the agent's words. Redline writes no prose itself, so a
run with no review has no such section rather than a heading with nothing
under it, and the file table lists only files someone actually wrote a
sentence about. GitHub's own Files tab already lists the paths and their
line counts. The prose is bounded so that it can never be the reason a
finding or a gate marker falls off the end of a body GitHub would reject.

Line comments are for what interrupts somebody usefully. A finding opens a
thread that has to be closed, so the reviewer's own `info` findings go in
the review body instead, and a pane's `info` still gets its line: a
measurement is a fact about the change and the line is where the fact is. A
finding whose own wording disqualifies it, "acceptable but worth noting" on a
warning, is withheld the way an unsure one is.

A reviewer finding that said it was unsure is not posted, unless the checking
pass verified it. The report folds those away behind a fold, and the pull
request used to carry them as ordinary comments, so a guess the page hid
arrived on the change looking like a measurement. The exception is what the
checking pass is for: a finding it kept on a line quoted out of the material
it was shown has been checked since the confidence field was written, so the
evidence decides and not the doubt that came before it. Otherwise the two
readers agree, and the body says how many were held back so a reviewer that
withheld something can be told from one that had nothing to say. Only the
reviewer's own findings: a pane's finding carries no confidence at all, so
this can never withhold something that was measured.
A repository that would rather see them can set `body_include: low-confidence`,
which folds them into a collapsed block on the pull request instead of holding
them back. This includes findings whose question says nothing would settle them
and hedged findings; they still never open a line comment and never gate.
A finding the checking pass ruled out is different. It stays on the report
with the reason and does not reach the pull request at all, not even as a
count.

A finding becomes a line-anchored comment only when its `file:line` is on a
changed line in the PR's diff; findings off the diff (or with no line) go in
the review body, so one stray line can never make GitHub reject the whole
review. It refuses unless the loaded session is that same PR. Posting is
idempotent by finding across the pull request: every comment carries a hidden
fingerprint marker, and a finding already said on the PR is not said again on
any later commit, so a push never repeats it. A new finding still posts, and
the review body restates the verdict and evidence for the current commit, so a
still-live finding does not read as fixed rather than being said twice. `gh`
supplies the credentials; Redline never handles a token. `--report-url` links
the full report (e.g. a CI artifact) from the review body.

Text the model wrote cannot carry a hidden comment. Redline keeps its own
bookkeeping in HTML comments and trusts them when it reads its posted reviews
back, so every finding message, summary, per-file note, walkthrough and reply
has `<!--` written as `&lt;!--` before it is posted. That includes text
inside code fences and code spans, since the readers scan the raw body. A
suggestion that holds `<!--` is left out of the comment. The markers Redline reads are only those that start
with `<!-- `.

Comments you sent an agent from the report page, and its replies, are posted
too, so a review done locally shows up on the pull request. Each exchange is a
line comment with your words quoted and the agent's reply under them, when its
line is on the new side of the diff; otherwise it goes in the review body under
"Review conversation". Each carries a hidden marker, so a re-post does not
repeat it, except that an exchange posted before the agent replied is posted
once more when the reply is there. Comments you queued and never sent stay in
your browser and are not posted.

`--profile PATH` is how a repo's merge gate reads the review. The YAML names
the hidden markers, which severities fail (default: error and warning), and
whether posting is author-only and whether the gate verdict must be of the
current PR HEAD. A review whose commit the PR has moved past still posts, with
a notice in the body; under `require_head` it carries no gate verdict, so it
cannot satisfy a gate that wants one covering the current commit. A pane that
applied but did not run fails the gate unless the profile says otherwise: a
missing check must not read as pass. `post` still uses event `COMMENT` and
never approves. A `pass` review with no blocking findings still posts, so a
later HEAD can clear a previous `fail`. Info findings stay visible but do
not get the gate's finding marker. See `redline-review.yml.example`.

`body_style` chooses the layout. `evidence` (the default) is the body above.
`walkthrough` reads like the author-published Copilot and Bugbot reviews:
reviewed-by and commit, a "What this change does" section, then a collapsible walkthrough
of every changed file. The walkthrough is sectioned the way the report's
drill-in is: one heading per language and role pair, and under it a table of
the group's files with the agent's one-line summary when it wrote one. Test
files have a section of their own rather than being left out, which is the
question a reviewer opens the walkthrough with. The table has only a File and
a What changed column unless `body_include` adds more; line counts go beside
the path, not in a column. Each extra column takes
width from the summary, and with enough of them GitHub wraps paths in the
middle, which is why this was a list for a while. A finding that names one of
the listed files appears under its table; any other finding goes in the list
after.

On a pull request Redline has reviewed before, run `redline review --since
COMMIT` with the commit the last review covered. The describing call then
writes a paragraph on what moved since then, and the session keeps it with
that commit and the files that changed. `post` puts it under a "Since the last
review" heading in place of "What this change does", and the walkthrough lists only the files
that changed since that commit. A session written before the moved files were
stored gets the whole walkthrough instead. This happens on its own whenever the session
has the paragraph; `--recap` makes it required, so a post that cannot carry
one is refused instead of falling back to the overview.

`body_include` decides how much of the report is included:

| Key | What it adds to the walkthrough |
|---|---|
| `intent` | the pull request's title and description, as "Stated intent" |
| `composition` | the lines-by-language-and-type table from the evidence body |
| `line-counts` | lines added and removed beside each file's path, and each group's totals on its heading |
| `test-totals` | test files as one heading per group with its totals, and no row per file |
| `generated-totals` | one heading with the count and totals of the generated files run left out |
| `evidence` | the one-line-per-pane evidence table, folded |
| `coverage` | an Uncovered column: added lines no test executed |
| `lint` | a Findings column: counts by severity, and the note that lint findings are on the report |
| `confirmations` | the checks that ran clean, folded |
| `unknowns` | what could not be determined, folded |
| `diff-links` | a link from each file to its diff on the Files tab, except test files |
| `low-confidence` | the reviewer's unsure and hedged findings, folded instead of withheld |

`low-confidence` is the one key that also applies to the evidence body.
`intent`, `evidence` and `line-counts` used to be written on every walkthrough;
the pull request already shows its own description and GitHub's Files tab its
own line counts, so a profile now asks for them. The Files tab shows the pull
request as it is now, so after a later push a diff link opens a newer diff than
the one the review read. All of it comes from the session `run` already wrote,
so posting still observes nothing.

## What a run prints

`run` says on stderr which change it is observing and in which tree, then
the panes it is about to run over how many files, each context provider as
it starts and as it finishes with what it resolved and how long it took,
anything that did not run with the reason, and one line on what the run came
to: files, findings, confirmations and unknowns. The unknowns count is the
one to watch; it is where a linter that would not start or a provider that
was not on PATH ends up, and `review --run` goes straight on to the model
without printing the report. `--verbose` (or `REDLINE_VERBOSE`) adds each
pane as it starts and finishes, with what it found and how long it took, and
the command line each provider ran, which is what a person told a provider
did not run needs in order to run it by hand. A `--prepare` step's own
output goes to stderr too, so `--format json` on stdout stays JSON.

## The report server

`run` prints `Report: <url>` on stderr. That URL works in Cursor and
Claude; `file://` often does not. Read the port from that line rather than
assuming 8765: the server identifies itself, so a port already held by
another repository's report is skipped for the next free one, and a server
already serving *this* `.redline` is reused. It shuts down after 30 minutes
idle, or on `redline serve --stop`.

Serving and opening are best effort. If the port cannot be had or no
browser can be launched, `run` warns and still exits 0: the report is on
disk either way, and a completed run must not report failure.

When `redline run` is started from a [herdr](https://herdr.dev) pane, which
is what happens when an agent running in herdr runs it, the page gets a Send
to agent button, in the bar at the foot of the page and in the file drawer.
It sends the comments you queued to that pane with `herdr agent prompt`, the
same payload Copy for the agent puts on the clipboard, plus the session
directory and the command the agent answers with. The pane is recorded in
`agent.json` in the session directory. A run started outside herdr removes
that file, and the buttons go with it. The server takes the request only from
the report page itself: it checks the `Origin` and `Sec-Fetch-Site` headers
and requires a JSON body, so another page open in the same browser cannot
type into your agent. If the agent is waiting on a permission prompt, the
button says so and nothing is sent.

A report shown inside a frame of another page, such as a saved `report.html`
in a viewer, can hand the queued comments to that page. There are four
messages, all through `postMessage`. The report posts `{type: "redline:ready"}`
to its parent once, when it starts. The parent answers `{type: "redline:host",
send: true}`, and the report ignores it unless it comes from its own parent.
The Send to agent buttons then show, and a press posts `{type: "redline:send",
text}` to the parent, where `text` is the payload Copy for the agent puts on
the clipboard. The report sends it only to the origin the answer came from, so
a parent with an opaque origin (`null`, as with a `file://` page) is not
accepted as a host. The buttons say Sending and are disabled until the parent
answers `{type: "redline:sent", ok, error}`. On `ok: true` the comments are
marked sent and the button says Sent. On `ok: false` they stay queued, the
buttons come back, and the `error` text is shown. If no answer comes within 10
seconds, the report treats the send as done, since an older parent does not
answer. The parent can post `{type: "redline:host", send: false}` later to hide
the buttons again, and `send: true` to show them. The herdr path above wins when both are there. A report that is not framed, or
whose parent never answers, shows only Copy for the agent.

What was sent is saved to `conversation.json` in the session directory. The
agent answers each comment with `redline reply --out DIR --id ID --text
TEXT`, and the page shows the reply under the comment within a few seconds,
without a reload. `redline post` puts each comment and its reply on the pull
request; see Posting.

## What never reaches the screen

Generated files leave the change before any pane or the report sees them,
so the coverage denominator counts files a reviewer would actually read.
Detection prefers what generators say about themselves: `git check-attr
linguist-generated`, then `Code generated ... DO NOT EDIT` and `@generated`
markers, then filenames only a generator produces.

Every exclusion is **named** on the report. Hiding a hand-written file is the
one way this can go wrong, and listing them is what makes that recoverable.

A generator that says nothing about itself, writing ordinary filenames with no
marker, is the case detection cannot reach. An `exclude:` list in
`.redline.yml` covers it:

```yaml
exclude:
  - "internal/oas/"     # a directory and everything under it
  - "**/*.gen.ts"       # a suffix only this repository knows
  - "*.snap"            # a bare name matches at any depth
```

Those paths leave the change the same way generated ones do, and are named on
the report the same way. The patterns read like `.gitignore`: `**` crosses
directories, `*` does not, and a trailing slash takes everything below.

Test file contents are not rendered either; they are counted, and the
coverage number stands in for reading them.

A pane the repository has no files for is not mentioned. A report on a
repository with no migrations says nothing about migrations, one with no
API spec says nothing about the contract, and a change with no coverable
file gets no coverage section, because naming an absence the reader already
knows about is noise and it buries the line that matters: a pane that did
apply and could not run, which is always stated. A pane the repository does
have that this change did not reach is listed, folded away, so the reader
can tell "not touched" from "not checked". `findings.json` keeps every pane
with its state (`ran`, `skipped`, `failed`, `not-applicable`) so an agent
reading it knows which panes exist.

## What use taught it

Dogfooding rung 1 on its own repository changed three things, all the same
mistake in different forms - a report that reads better than the facts
support:

- A change no pane covered rendered as `Findings: None` with "every applicable
  check ran". Reports now carry a `coverage` count and lead with a banner when
  Redline examined none of the change.
- A confirmation said "1 migration file is byte-identical" while its sibling
  was flagged as modified. Confirmations now require the whole set to hold;
  a partial result is an unknown with the denominator stated.
- Check 1 reported `blob a007a0ec → 933f33a1`. It now captures the unified SQL
  diff and shows it beside the finding.

A fourth lesson reshaped the tool itself. Redline once ran the agent's
review: reviewer adapters, a packet of facts for the agent to judge, a
context brief, a Copilot-shaped posted review built from agent prose. None
of it made reviews better than the agents produce on their own, and it was
cut. The agent came back in a different role, as a reviewer that
reads `findings.json` and writes `review.json`, which Redline renders beside
its own facts. The reasoning and the removal inventory are in
`redline-design.md`.

## Layout

```
cmd/redline           CLI
cmd/redline-graphify-context
                      context provider: a Graphify graph to an envelope
cmd/redline-scout     context provider: a model chooses what the reviewer
                      needs; this program copies the bytes
internal/change       the change under review: files, diffs, classification;
                      generated-file detection
internal/cover        diff coverage from an existing profile
internal/boundary     the check that keeps a language toolchain out of here
internal/envelope     the context contract, and budgeting it to a ceiling
internal/eval         scoring a review against annotated fixtures, offline
internal/findings     wire format: doctor's schema, reimplemented and extended
internal/gitx         git layer (observe; fetch/worktrees for PR/branch)
internal/graphify     the graph provider's own half: Graphify's schema to
                      roles, and nothing else in here may import it
internal/scout        the scout provider's own half: the tool loop, the cost
                      governor, and the rule that content comes from the tree
internal/pane         the observe/diff pane interface
internal/pane/lint         lint delta, suppression triage, config drift
internal/pane/migrations   migration hygiene
internal/pane/openapi      contract breaking-change diff
internal/pane/parity       capabilities added to one of a set of parallel
                           implementations and not its siblings
internal/dispositions what became of each review finding on past pull requests
internal/post         the PR review payload and merge-gate profile
internal/provider     finding and running language context providers
internal/postmortem   what a review did, kept for `redline postmortem`
internal/review       the model calls: prompts, schema, cost
internal/review/prompts    the prompt text, embedded at build time
internal/report       markdown and self-contained HTML
internal/run          dispatcher
internal/target       working tree, branch, or PR
skills/redline        the agent skill that drives the binary
skills/redline-setup  the skill that wires a repository's tools into it
```
