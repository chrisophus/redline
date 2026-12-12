package run

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/findings"
	"github.com/chrisophus/redline/internal/target"
)

// A pull request that came from a snapshot is never read through gh: its threads are the snapshot's, and
// a snapshot without them is named as an absence.
func TestPriorReviewOfASnapshotNeverCallsGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // gh could not run if it were asked to
	tgt := &target.Target{Kind: target.KindPR, PR: &target.PullRequest{
		Number: 7, URL: "https://github.com/o/r/pull/7", FromSnapshot: true,
		Threads: json.RawMessage(`{"data":{"viewer":{"login":"x"},"repository":{"pullRequest":{"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}`)}}
	rep := &findings.Report{}
	threads, absent := priorReview(rep, tgt, nil)
	if len(threads) != 0 || len(absent) != 0 || len(rep.Unknowns) != 0 {
		t.Fatalf("threads %v, absent %v, unknowns %v", threads, absent, rep.Unknowns)
	}

	tgt.PR.Threads = nil
	rep = &findings.Report{}
	_, absent = priorReview(rep, tgt, nil)
	if len(absent) != 1 || !strings.Contains(absent[0], "the snapshot carries no review threads") || len(rep.Unknowns) != 1 {
		t.Errorf("absent %v, unknowns %v", absent, rep.Unknowns)
	}
}
