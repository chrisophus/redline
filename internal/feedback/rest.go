package feedback

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/chrisophus/redline/internal/ghapi"
	"github.com/chrisophus/redline/internal/post"
)

// restComment is one pull request review comment as the REST API returns it.
type restComment struct {
	ID           int64  `json:"id"`
	InReplyToID  *int64 `json:"in_reply_to_id"`
	Path         string `json:"path"`
	Line         *int   `json:"line"`
	OriginalLine *int   `json:"original_line"`
	CreatedAt    string `json:"created_at"`
	Body         string `json:"body"`
	User         struct {
		Login string `json:"login"`
	} `json:"user"`
	Reactions struct {
		Up   int `json:"+1"`
		Down int `json:"-1"`
	} `json:"reactions"`
}

// restReview is one pull request review as the REST API returns it.
type restReview struct {
	Body string `json:"body"`
	User struct {
		Login string `json:"login"`
	} `json:"user"`
}

// fetchREST builds the same threads as Parse from two REST lists, for a
// machine that reaches GitHub over REDLINE_GITHUB_API and has no gh.
//
// REST cannot say whether a thread was resolved, so Resolved stays false and
// ResolvedUnknown is set. The viewer's login cannot be asked for either, so it
// is REDLINE_GH_LOGIN, and without it the read fails rather than guessing.
func fetchREST(c ghapi.Client, owner, repo string, number int) ([]Thread, error) {
	if strings.TrimSpace(loginFromEnv()) == "" {
		return nil, errors.New("reading a pull request's threads over REDLINE_GITHUB_API needs " + loginEnv + " set to the login Redline posts as")
	}
	base := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	comments, err := ghapi.All[restComment](c, base+"/comments")
	if err != nil {
		return nil, err
	}
	reviews, err := ghapi.All[restReview](c, base+"/reviews")
	if err != nil {
		return nil, err
	}
	return threadsFromREST(comments, reviews), nil
}

func threadsFromREST(comments []restComment, reviews []restReview) []Thread {
	sort.SliceStable(comments, func(i, j int) bool { return comments[i].CreatedAt < comments[j].CreatedAt })
	replies := map[int64][]restComment{}
	var roots []restComment
	for _, c := range comments {
		if c.InReplyToID == nil {
			roots = append(roots, c)
		} else {
			replies[*c.InReplyToID] = append(replies[*c.InReplyToID], c)
		}
	}
	if len(roots) > maxThreads {
		roots = roots[:maxThreads]
	}
	var out []Thread
	for _, first := range roots {
		fp, ok := post.FindingFingerprint(first.Body)
		if !ok {
			continue
		}
		t := Thread{
			Fingerprint:     fp,
			File:            first.Path,
			Said:            post.StripMarkers(first.Body),
			Question:        post.QuestionIn(first.Body),
			Outdated:        first.Line == nil,
			Up:              first.Reactions.Up,
			Down:            first.Reactions.Down,
			ResolvedUnknown: true,
		}
		switch {
		case first.Line != nil:
			t.Line = *first.Line
		case first.OriginalLine != nil:
			t.Line = *first.OriginalLine
		}
		for _, c := range replies[first.ID] {
			body := post.StripMarkers(c.Body)
			if body == "" {
				continue
			}
			t.Replies = append(t.Replies, Reply{Author: c.User.Login, Body: body})
		}
		out = append(out, t)
	}
	var bodies []reviewBody
	for _, r := range reviews {
		bodies = append(bodies, reviewBody{Author: r.User.Login, Body: r.Body})
	}
	return finish(out, bodies, "")
}

func loginFromEnv() string { return postingLogin("") }
