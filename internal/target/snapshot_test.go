package target

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

// writeSnapshot saves a snapshot for pull request 7 to a file.
func writeSnapshot(t *testing.T, mutate func(*Snapshot)) string {
	t.Helper()
	s := &Snapshot{Version: SnapshotVersion, PR: PullRequest{Number: 7, Title: "t", URL: "https://github.com/o/r/pull/7"}}
	mutate(s)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "pr.json")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A snapshot resolves the pull request from the clone alone: no gh on PATH, an origin that cannot be
// reached, and a base branch ref that is behind. The base is the merge base the snapshot names.
func TestSnapshotResolvesWithoutGHOrTheNetwork(t *testing.T) {
	dir := initRepo(t)
	mergeBase := gitOut(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "remote", "add", "origin", "https://127.0.0.1:1/none.git")
	writeCommit(t, dir, "feature.txt", "feat\n", "feature")
	head := gitOut(t, dir, "rev-parse", "HEAD")
	runGit(t, dir, "checkout", "-q", "--detach", mergeBase) // not on the head, so a worktree is made

	snap := writeSnapshot(t, func(s *Snapshot) {
		s.PR.HeadRefOid, s.PR.MergeBase, s.PR.BaseRefOid = head, mergeBase, "ffffffffffffffffffffffffffffffffffffffff"
		s.PriorThreads = json.RawMessage(`{"data":{}}`)
	})
	// git is needed and gh must not be: if it sits beside git there is nothing to show.
	t.Setenv("PATH", filepath.Dir(mustLookGit(t)))
	if _, err := exec.LookPath("gh"); err == nil {
		t.Skip("gh is in the same directory as git")
	}
	tgt, err := Resolve(Options{Dir: dir, PR: "7", Snapshot: snap})
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Kind != KindPR || tgt.Head != head || tgt.Base != mergeBase {
		t.Fatalf("target = %+v, want head %s base %s", tgt, head, mergeBase)
	}
	if !tgt.PR.FromSnapshot || string(tgt.PR.Threads) != `{"data":{}}` {
		t.Errorf("the pull request does not say it came from a snapshot: %+v", tgt.PR)
	}
	if !tgt.Detached {
		t.Error("the head was not checked out in a worktree of its own")
	}
	defer func() { _ = tgt.Cleanup(dir) }()
}

func mustLookGit(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	return p
}

func TestSnapshotNamesWhatIsWrong(t *testing.T) {
	dir := initRepo(t)
	base := gitOut(t, dir, "rev-parse", "HEAD")
	const gone = "1111111111111111111111111111111111111111"
	for _, c := range []struct {
		name string
		opts Options
		mut  func(*Snapshot)
		want string
	}{
		{"another pull request", Options{PR: "8"}, func(s *Snapshot) { s.PR.HeadRefOid, s.PR.MergeBase = base, base }, "#7, not 8"},
		{"a head the clone lacks", Options{PR: "7"}, func(s *Snapshot) { s.PR.HeadRefOid, s.PR.MergeBase = gone, base }, "no commit 1111111"},
		{"a merge base the clone lacks", Options{PR: "7"}, func(s *Snapshot) { s.PR.HeadRefOid, s.PR.MergeBase = base, gone }, "base of pull request #7"},
		{"no merge base", Options{PR: "7"}, func(s *Snapshot) { s.PR.HeadRefOid = base }, "lacks the number, the head or the merge base"},
		{"another version", Options{PR: "7"}, func(s *Snapshot) { s.Version = 99; s.PR.HeadRefOid, s.PR.MergeBase = base, base }, "version 99"},
	} {
		c.opts.Dir = dir
		c.opts.Snapshot = writeSnapshot(t, c.mut)
		if _, err := Resolve(c.opts); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %v, want it to say %q", c.name, err, c.want)
		}
	}
	if _, err := Resolve(Options{Dir: dir, Snapshot: "x.json"}); err == nil || !strings.Contains(err.Error(), "goes with --pr") {
		t.Errorf("a snapshot without --pr: %v", err)
	}
}

// --base still wins over the snapshot's merge base.
func TestSnapshotYieldsToAnExplicitBase(t *testing.T) {
	dir := initRepo(t)
	first := gitOut(t, dir, "rev-parse", "HEAD")
	writeCommit(t, dir, "b.txt", "b\n", "second")
	second := gitOut(t, dir, "rev-parse", "HEAD")
	snap := writeSnapshot(t, func(s *Snapshot) { s.PR.HeadRefOid, s.PR.MergeBase = second, first })
	tgt, err := Resolve(Options{Dir: dir, PR: "7", Snapshot: snap, Base: second})
	if err != nil {
		t.Fatal(err)
	}
	if tgt.Base != second {
		t.Errorf("base %s, want the explicit %s", tgt.Base, second)
	}
}

// CaptureSnapshot asks gh for the pull request and for GitHub's merge base, and keeps the threads.
func TestCaptureSnapshotUsesGitHubsMergeBase(t *testing.T) {
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
  "pr view"*) echo '{"number":7,"title":"t","body":"b","author":{"login":"a"},"url":"https://github.com/o/r/pull/7","baseRefName":"main","baseRefOid":"aaaa","headRefName":"f","headRefOid":"bbbb","isDraft":false,"files":[{"path":"x.go"}]}' ;;
  "api repos/o/r/compare/aaaa...bbbb --jq .merge_base_commit.sha") echo cccc ;;
  *) echo "unexpected: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	snap, err := CaptureSnapshot(t.TempDir(), "7", func(owner, repo string, n int) ([]byte, error) {
		if owner != "o" || repo != "r" || n != 7 {
			t.Errorf("threads asked for %s/%s#%d", owner, repo, n)
		}
		return []byte(`{"data":1}`), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if snap.PR.MergeBase != "cccc" || snap.PR.BaseRefOid != "aaaa" || snap.PR.HeadRefOid != "bbbb" || string(snap.PriorThreads) != `{"data":1}` {
		t.Errorf("snapshot = %+v", snap)
	}
}
