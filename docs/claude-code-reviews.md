# Review with Claude Code

`scripts/redline-claude` runs Redline's observation, asks the locally signed-in
Claude Code CLI to review the saved session, and writes `review.json`. It runs
the observation again to merge the review into the reports and archive it under
the reviewed head. It supports committed targets, including pull requests.

The wrapper uses Claude Code's subscription login. It checks `claude auth status`
and accepts `claude.ai` and `oauth_token` authentication methods. It preserves
`CLAUDE_CODE_OAUTH_TOKEN` for Claude Code and removes inherited Anthropic API
credentials and provider overrides from the Claude process. It does not extract
or save subscription tokens. Both the authentication check and review disable
user, project, and local settings with `--setting-sources ""`. Explicit settings
disable hooks and auto memory, and exclude instruction files with
`claudeMdExcludes: ["**"]`. Managed configuration can still apply.

```sh
claude auth login
REDLINE_REAL_BIN=/usr/local/bin/redline scripts/redline-claude review \
  --run --pr 123 --session studio --model sonnet --effort high \
  --call-turns 35 --allow-missing-coverage --no-lint
```

Python 3, Redline, and a current Claude Code CLI must be on the worker. Set
`CLAUDE_BIN` if Claude Code is elsewhere. Pass either `--session NAME` or
`--out DIR`. Observation flags are passed to `redline run`. Claude Code gets
Read, Glob, and Grep tools in the saved target's checkout. Shell and file editing
tools are unavailable. MCP servers and hooks are disabled for the review call.
The CLI runs in restricted mode with `dontAsk` and no blanket tool approvals.
Explicit settings block reads outside working directories and deny Claude
configuration and credential files. Reads that need permission are denied.
Symlinks do not grant access to their targets outside the checkout. Use a Claude
Code version that supports `--restricted` and
`permissions.blockReadsOutsideWorkingDirectories`.
The pull request's instruction files can be read as evidence, but are excluded
from automatic instruction loading. The wrapper does not ask Claude to follow
repository review instructions.
The wrapper checks the structured result and writes it atomically. A failed
Claude call leaves the previous review file in place and exits with an error.
It does not post a review itself.

`--call-turns` caps Claude Code turns. `--timeout` caps the Claude review call in
seconds, default 1800. The wrapper accepts `--max-cost`, `--defer-context`, and
`--since` for compatibility with Studio's API review arguments. It drops each
with a warning. `--max-cost` does not impose a dollar cap, `--defer-context`
does not defer the session's context, and `--since` still produces a review of
the full committed change. It does not produce an incremental recap.
Other API review flags are also consumed with warnings, including `--verify`,
`--no-synopsis`, `--cohorts`, `--samples`, `--note`, and `--api`. Their values do
not reach `redline run` or select behavior in Claude Code. `--effort` accepts
`low`, `medium`, `high`, `xhigh`, and `max`. `review --dry-run` and `review --stats`
pass through to Redline without calling Claude Code.
The wrapper does not report a subscription review as dollar spend. Subscription
limits still apply. Context providers configured in `.redline.yml`, including
`redline-scout`, still run during observation and may incur their own API costs.
Use `--no-context` to skip all context providers when that is required.
When Claude reports an error, including a usage limit, the wrapper includes
Claude's result text in its error message and keeps the previous review file.

## Prompt size

The wrapper sends the whole session to Claude Code in the prompt. A large
change can push that past the model's context window and fail with "Prompt is
too long". The wrapper measures the finished prompt in bytes and keeps it under
`--max-prompt-bytes`, default 1,000,000. That is about 500,000 tokens at the
roughly 2 bytes to a token seen on a failed request.

A prompt over the limit is trimmed on a copy. The saved `session.json`, and the
check that it did not change during the review, see the original. What is left
out, in order:

1. Expansions, whole ones, lowest `priority` first. Among equal priorities the
   ones that come first in the session go first, so the same session always
   gives the same prompt.
2. Only when no expansions are left and the prompt is still too big, the full
   text of the files (`change.files[].head`).

Diffs, measured findings and prior review comments are never left out. If the
prompt is over the limit even then, the wrapper stops before calling Claude Code
and reports the prompt size and the limit. Raise `--max-prompt-bytes` or review
a smaller change.

When something is left out, the prompt says how many expansions went, by role,
and that the reviewer can read the source for them. The wrapper prints the same
line on stderr. The reviewer has Read, Glob and Grep in the checkout.

## Sandbox Studio

Install the wrapper outside home directories, alongside the real Redline binary.
Keep the name `redline-claude` so its default `redline` lookup reaches the real
binary. Point the host's `studio.yaml` at the wrapper:

```yaml
changes:
  redline_bin: /usr/local/bin/redline-claude
  review_login: claude
```

Use review arguments like these in the lab's `.sandbox/studio.yaml` manifest:

```yaml
ticket_ready:
  review: [--model, sonnet, --effort, high, --call-turns, "35", --allow-missing-coverage, --no-lint]
```

Studio supplies `review --run --pr N --base REF --session studio` and adds
`--since COMMIT` after the first review. Existing manifests can keep
`--max-cost` and `--defer-context` when switching between API and CLI reviews.
Other commands, including `version`, `run`, and `post`, pass through to the real
Redline binary. Studio can keep its existing dry-run and posting steps.

The Claude CLI must be installed on the worker. Studio can supply its login
through `CLAUDE_CODE_OAUTH_TOKEN` or link an interactive login into the slot's
HOME, as it does for agent turns. The review check needs that same login setup.
Changing `redline_bin` alone does not give the review process a subscription
login. The review needs a separate HOME and Claude configuration directory that
the agent under review cannot write. Disabling settings does not protect login
files from another process that can write them. Studio's `review_login: claude`
uses a separate review home and supplies the login. Worker provisioning must
make the executable and login available in the sandbox, with a writable Claude
configuration directory and network access to
Anthropic. Do not put credentials in a repository or manifest. The wrapper
does not change Studio's sandbox or provision authentication.

The CLI invocation follows Anthropic's documented
[programmatic Claude Code interface](https://code.claude.com/docs/en/headless).
Anthropic's [authentication terms](https://code.claude.com/docs/en/legal-and-compliance)
distinguish a user running the unmodified Claude Code binary from an application
that intermediates subscription credentials. This script runs that binary with
its own login; it does not establish permission to share one subscription among
workers or users.

Run the wrapper tests with:

```sh
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py' -v
```

A live canary test on Claude Code 2.1.353 used the wrapper's review flags.
Read returned the file inside the checkout. The result recorded six permission
denials: outside Read, Read under `/tmp/claude-1000`, Read through an outside
symlink, Read through a dummy credential symlink, outside Glob, and outside
Grep. The outside canary contents did not appear in the response. This tests
the installed CLI's behavior; the mocked tests check that the wrapper keeps
the flags and settings used for that test.
