package post

import (
	"fmt"
	"os"
	"strings"

	"github.com/chrisophus/redline/internal/findings"
	"gopkg.in/yaml.v3"
)

// Profile tells post how to stamp a review so a merge gate can read it.
// Without one, post still writes a COMMENT review; it just does not emit
// pass/fail markers or enforce author/HEAD checks.
//
// Markers are repository policy, not Redline's identity. A gate might look for
// example-agent-review:v1; every repository names its own.
type Profile struct {
	ReviewMarker  string
	FindingMarker string
	Blocking      []findings.Severity
	AuthorOnly    bool
	RequireHead   bool
	// FailClosedPane turns a pane that applied to the change but did not run
	// into fail, even when no findings were produced. A missing check must not
	// read as pass.
	FailClosedPane bool
	// BodyStyle selects the review body layout: "evidence" (default, the
	// one-line-per-pane body) or "walkthrough" (a Copilot-style body with
	// stated intent, a per-file walkthrough, and evidence folded away).
	BodyStyle string
	// BodyInclude names the optional walkthrough sections, so a repository
	// decides how much of the report reaches the pull request. Empty is the
	// lean walkthrough (file plus summary); the keys are in bodySections.
	BodyInclude map[string]bool
}

type profileFile struct {
	ReviewMarker   string   `yaml:"review_marker"`
	FindingMarker  string   `yaml:"finding_marker"`
	Blocking       []string `yaml:"blocking"`
	AuthorOnly     *bool    `yaml:"author_only"`
	RequireHead    *bool    `yaml:"require_head"`
	FailClosedPane *bool    `yaml:"fail_closed_pane"`
	BodyStyle      string   `yaml:"body_style"`
	BodyInclude    []string `yaml:"body_include"`
}

// BodyStyle values.
const (
	BodyEvidence    = "evidence"
	BodyWalkthrough = "walkthrough"
)

// bodySections are the optional walkthrough add-ons body_include may name.
//
// intent, evidence and line-counts used to be written on every walkthrough.
// They are opt-in because the pull request already shows its own description,
// and GitHub's Files tab already gives each file's line counts.
var bodySections = map[string]bool{
	"coverage": true, "lint": true, "confirmations": true, "unknowns": true,
	"low-confidence": true, "diff-links": true,
	"intent": true, "evidence": true, "composition": true, "line-counts": true,
	"test-totals": true, "generated-totals": true,
}

// bodySectionNames lists the keys for the error a bad key gets.
const bodySectionNames = "coverage, lint, confirmations, unknowns, low-confidence, diff-links, " +
	"intent, evidence, composition, line-counts, test-totals, generated-totals"

// includes reports whether a walkthrough body carries an optional section.
func (p *Profile) includes(section string) bool {
	return p != nil && p.BodyInclude[section]
}

// Includes is includes for the command, which skips the gh call for the
// stated intent when the profile does not show it.
func (p *Profile) Includes(section string) bool { return p.includes(section) }

// LoadProfile reads a YAML profile. Missing optional fields default to the
// strict merge-gate shape: error and warning block, author-only, HEAD must
// match, a pane that applied and did not run is fail.
func LoadProfile(path string) (*Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("profile: %w", err)
	}
	var f profileFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("profile %s: %w", path, err)
	}
	if strings.TrimSpace(f.ReviewMarker) == "" || strings.TrimSpace(f.FindingMarker) == "" {
		return nil, fmt.Errorf("profile %s: review_marker and finding_marker are required", path)
	}
	p := &Profile{
		ReviewMarker:   strings.TrimSpace(f.ReviewMarker),
		FindingMarker:  strings.TrimSpace(f.FindingMarker),
		AuthorOnly:     true,
		RequireHead:    true,
		FailClosedPane: true,
	}
	if f.AuthorOnly != nil {
		p.AuthorOnly = *f.AuthorOnly
	}
	if f.RequireHead != nil {
		p.RequireHead = *f.RequireHead
	}
	if f.FailClosedPane != nil {
		p.FailClosedPane = *f.FailClosedPane
	}
	if len(f.Blocking) == 0 {
		p.Blocking = []findings.Severity{findings.SeverityError, findings.SeverityWarning}
	} else {
		for _, s := range f.Blocking {
			sev, err := parseSeverity(s)
			if err != nil {
				return nil, fmt.Errorf("profile %s: %w", path, err)
			}
			p.Blocking = append(p.Blocking, sev)
		}
	}
	p.BodyStyle = strings.ToLower(strings.TrimSpace(f.BodyStyle))
	if p.BodyStyle == "" {
		p.BodyStyle = BodyEvidence
	}
	if p.BodyStyle != BodyEvidence && p.BodyStyle != BodyWalkthrough {
		return nil, fmt.Errorf("profile %s: body_style %q is not %s or %s", path, p.BodyStyle, BodyEvidence, BodyWalkthrough)
	}
	if len(f.BodyInclude) > 0 {
		p.BodyInclude = map[string]bool{}
		for _, s := range f.BodyInclude {
			key := strings.ToLower(strings.TrimSpace(s))
			if !bodySections[key] {
				return nil, fmt.Errorf("profile %s: body_include %q is not one of %s", path, s, bodySectionNames)
			}
			p.BodyInclude[key] = true
		}
	}
	return p, nil
}

func parseSeverity(s string) (findings.Severity, error) {
	switch findings.Severity(strings.ToLower(strings.TrimSpace(s))) {
	case findings.SeverityError:
		return findings.SeverityError, nil
	case findings.SeverityWarning:
		return findings.SeverityWarning, nil
	case findings.SeverityInfo:
		return findings.SeverityInfo, nil
	default:
		return "", fmt.Errorf("unknown blocking severity %q (want error, warning, or info)", s)
	}
}

// Blocks reports whether this severity fails the gate.
func (p *Profile) Blocks(s findings.Severity) bool {
	if p == nil {
		return false
	}
	for _, b := range p.Blocking {
		if b == s {
			return true
		}
	}
	return false
}

// GateVerdict is pass when nothing blocking is present and every pane that
// applied to the change ran. fail otherwise. Empty profile yields an empty
// string: post is not attesting.
//
// Only deterministic findings reach the gate. A reviewer's finding is
// nondeterministic and costs money to reproduce, so gating on one gives a
// merge queue a verdict the author cannot re-derive, and a gate that blocks
// on something you cannot reproduce is bypassed within a month. A pane's
// finding gates the merge; a reviewer's finding only advises. Some reviewer
// finding will eventually seem important enough to block on anyway, and the
// answer to that is no.
func GateVerdict(rep *findings.Report, p *Profile) string {
	if p == nil {
		return ""
	}
	if p.FailClosedPane && rep != nil && len(rep.FailedSubstrates()) > 0 {
		return "fail"
	}
	if rep != nil {
		for _, f := range rep.Findings {
			if gates(f) && p.Blocks(f.Severity) {
				return "fail"
			}
		}
	}
	return "pass"
}

// gates reports whether a finding is one the merge gate may act on.
func gates(f findings.Finding) bool {
	return f.Source != findings.SourceLLM
}

// reviewAttestMarker is the hidden line a merge gate scans for. An empty
// verdict is a review that attests nothing, so it carries no marker.
func reviewAttestMarker(p *Profile, verdict, head string) string {
	if p == nil || verdict == "" {
		return ""
	}
	return marker(fmt.Sprintf("%s verdict=%s head=%s", p.ReviewMarker, verdict, head))
}

// findingAttestMarker tags one blocking inline finding. Severity is mapped to
// the high/medium/low vocabulary GitHub review gates already parse.
//
// A reviewer's finding never gets a marker, whatever severity it claims. It
// is still posted and still visible; it just does not open a blocking thread.
// See GateVerdict.
func findingAttestMarker(p *Profile, f findings.Finding) string {
	if p == nil || !gates(f) || !p.Blocks(f.Severity) {
		return ""
	}
	return marker(fmt.Sprintf("%s severity=%s", p.FindingMarker, gateSeverity(f.Severity)))
}

func gateSeverity(s findings.Severity) string {
	switch s {
	case findings.SeverityError:
		return "high"
	case findings.SeverityWarning:
		return "medium"
	default:
		return "low"
	}
}

// AttestedVerdict returns the last attesting review's verdict for this head,
// or empty if none.
func AttestedVerdict(bodies []string, markerName, head string) string {
	if markerName == "" || head == "" {
		return ""
	}
	var last string
	prefix := "<!-- " + markerName
	for _, body := range bodies {
		for _, line := range strings.Split(body, "\n") {
			if !strings.Contains(line, prefix) {
				continue
			}
			if parseMarkerField(line, "head") != head {
				continue
			}
			if v := parseMarkerField(line, "verdict"); v != "" {
				last = v
			}
		}
	}
	return last
}

func parseMarkerField(line, field string) string {
	key := field + "="
	i := strings.Index(line, key)
	if i < 0 {
		return ""
	}
	v := line[i+len(key):]
	if j := strings.IndexAny(v, " >"); j >= 0 {
		v = v[:j]
	}
	return strings.TrimSpace(v)
}
