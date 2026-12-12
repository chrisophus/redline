package target

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/chrisophus/redline/internal/gitx"
)

// SnapshotVersion is the format of a snapshot file.
const SnapshotVersion = 1

// Snapshot is what GitHub said about a pull request at one moment, written
// by `redline snapshot` and read by `--pr-snapshot`.
//
// It exists for a machine that has the pull request's commits but no GitHub
// access: a worker clone that holds the branch and nothing else. Whoever has
// the credentials takes the snapshot and sends the file along. The review
// then runs without calling gh or fetching, and it reviews the same base
// GitHub would, which a stale origin/<base> in the clone cannot promise.
type Snapshot struct {
	Version int         `json:"version"`
	PR      PullRequest `json:"pr"`
	// PriorThreads is the raw reply to the review-threads query, so the
	// review can see what the pull request has already heard. Empty when the
	// snapshot was taken without it.
	PriorThreads json.RawMessage `json:"priorThreads,omitempty"`
}

// LoadSnapshot reads a snapshot file.
func LoadSnapshot(path string) (*Snapshot, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading the pull request snapshot: %w", err)
	}
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("the pull request snapshot %s is not valid: %w", path, err)
	}
	if s.Version != SnapshotVersion {
		return nil, fmt.Errorf("the pull request snapshot %s has version %d, this redline reads version %d",
			path, s.Version, SnapshotVersion)
	}
	if s.PR.Number == 0 || s.PR.HeadRefOid == "" || s.PR.MergeBase == "" {
		return nil, fmt.Errorf("the pull request snapshot %s lacks the number, the head or the merge base", path)
	}
	return &s, nil
}

// resolveSnapshotPR resolves a pull request from a snapshot and the commits
// already in the clone. It never calls gh and never fetches: a commit the
// clone does not hold is an error that names it, since fetching it is the
// one thing this path cannot do.
func resolveSnapshotPR(repo *gitx.Repo, opts Options) (*Target, error) {
	snap, err := LoadSnapshot(opts.Snapshot)
	if err != nil {
		return nil, err
	}
	pr := &snap.PR
	if !samePR(opts.PR, pr) {
		return nil, fmt.Errorf("the snapshot is for pull request #%d, not %s", pr.Number, opts.PR)
	}
	pr.Threads, pr.FromSnapshot = snap.PriorThreads, true
	base := strings.TrimSpace(opts.Base)
	if base == "" {
		base = pr.MergeBase
	}
	if !repo.Exists(base) {
		return nil, fmt.Errorf("the clone has no commit %s, the base of pull request #%d", shortSHA(base), pr.Number)
	}
	head := pr.HeadRefOid
	if !repo.Exists(head) {
		return nil, fmt.Errorf("the clone has no commit %s, the head of pull request #%d", shortSHA(head), pr.Number)
	}
	if dir, ok := localCheckout(repo, head); ok {
		return &Target{Kind: KindPR, Dir: dir, Head: head, Base: base, PR: pr}, nil
	}
	dir, err := repo.AddWorktree(head)
	if err != nil {
		return nil, err
	}
	return &Target{Kind: KindPR, Dir: dir, Head: head, Base: base, PR: pr, Detached: true}, nil
}

// CaptureSnapshot reads a pull request from GitHub through gh, run in dir.
// threads reads the review threads; when it fails the snapshot is still
// written, without them, and the review says it could not see them. The merge
// base is GitHub's own answer from the compare API, the commit its diff of the
// pull request starts from.
func CaptureSnapshot(dir, ref string, threads func(owner, repo string, number int) ([]byte, error)) (*Snapshot, error) {
	pr, err := fetchPR(dir, ref, "")
	if err != nil {
		return nil, err
	}
	owner, repo, err := pr.OwnerRepo()
	if err != nil {
		return nil, err
	}
	if pr.BaseRefOid == "" || pr.HeadRefOid == "" {
		return nil, fmt.Errorf("gh did not give the base and head commits of pull request #%d", pr.Number)
	}
	cmd := exec.Command("gh", "api", fmt.Sprintf("repos/%s/%s/compare/%s...%s", owner, repo, pr.BaseRefOid, pr.HeadRefOid),
		"--jq", ".merge_base_commit.sha")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		detail := ""
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			detail = strings.TrimSpace(string(ee.Stderr))
		}
		return nil, fmt.Errorf("gh api compare for pull request #%d: %s", pr.Number, detail)
	}
	pr.MergeBase = strings.TrimSpace(string(out))
	if pr.MergeBase == "" {
		return nil, fmt.Errorf("GitHub gave no merge base for pull request #%d", pr.Number)
	}
	snap := &Snapshot{Version: SnapshotVersion, PR: *pr}
	if threads != nil {
		if raw, terr := threads(owner, repo, pr.Number); terr == nil {
			snap.PriorThreads = raw
		} else {
			fmt.Fprintf(os.Stderr, "redline: snapshot without review threads: %v\n", terr)
		}
	}
	return snap, nil
}
