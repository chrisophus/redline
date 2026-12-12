package main

import (
	"encoding/json"
	"errors"
	"flag"
	"os"

	"github.com/chrisophus/redline/internal/feedback"
	"github.com/chrisophus/redline/internal/target"
)

// cmdSnapshot writes what GitHub says about a pull request to stdout, for a
// machine that has the commits but no way to ask GitHub (see target.Snapshot).
// It is the one step of a snapshot-based review that needs credentials, and
// it only reads.
func cmdSnapshot(o opts) error {
	if o.pr == "" {
		return errors.New("snapshot needs --pr N")
	}
	snap, err := target.CaptureSnapshot(".", o.pr, feedback.Fetch)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(snap)
}

func snapshotFlags(fs *flag.FlagSet, o *opts) { prFlag(fs, o) }

const snapshotHelp = `redline snapshot - write a pull request's GitHub facts to a file

usage:
  redline snapshot --pr N|URL > pr.json

Writes the pull request's number, title, description, base and head commits,
the commit GitHub says the branch left the base at, its changed files and the
review threads on it. It reads from GitHub through gh and changes nothing.

Give the file to a machine that has the pull request's commits but no GitHub
access, and review there with:

  redline review --run --pr N --pr-snapshot pr.json

That review calls neither gh nor git fetch. It compares against the commit in
the file, so a clone whose copy of the base branch is old reviews the same
change GitHub shows. The clone has to hold the head and the merge base; the
review stops and names the commit when it does not.

flags:
  --pr N|URL        the pull request to describe
`
