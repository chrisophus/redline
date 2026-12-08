// Package screenshots reads pictures of a changed interface that the caller
// took. Redline does not drive a browser, so a UI change's "What it looks
// like" section is only as good as what the caller hands over.
//
// The folder holds one picture per route, named for the route's slug:
//
//	<slug>.png            the route after the change
//	after/<slug>.png      the same, when before/ is also given
//	before/<slug>.png     the route before the change
//	manifest.json         optional: route, viewport, console errors and
//	                      failed requests per slug
//
// A picture in after/ wins over one at the top level with the same slug.
package screenshots

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// MaxImageBytes is the largest picture kept. Pictures are copied into the
// session and embedded in the HTML report, so one huge full-page capture would
// make every later page load slow.
const MaxImageBytes = 4 << 20

// Route is one captured route.
type Route struct {
	Slug     string `json:"slug"`
	Route    string `json:"route,omitempty"`
	Viewport string `json:"viewport,omitempty"`
	// Before and After are PNG bytes. Either may be empty.
	Before         []byte   `json:"before,omitempty"`
	After          []byte   `json:"after,omitempty"`
	ConsoleErrors  []string `json:"consoleErrors,omitempty"`
	FailedRequests []string `json:"failedRequests,omitempty"`
}

// Name is what a reader should see for the route: its path when the manifest
// gave one, the slug otherwise.
func (r Route) Name() string {
	if r.Route != "" {
		return r.Route
	}
	return r.Slug
}

// Set is everything read from one folder.
type Set struct {
	Routes []Route `json:"routes"`
	// Skipped says, per picture left out, why. The caller learns of it in the
	// report rather than finding a route quietly missing.
	Skipped []string `json:"skipped,omitempty"`
}

type manifestEntry struct {
	Slug           string   `json:"slug"`
	Route          string   `json:"route"`
	Viewport       string   `json:"viewport"`
	ConsoleErrors  []string `json:"consoleErrors"`
	FailedRequests []string `json:"failedRequests"`
}

// Load reads dir. A folder with no picture and no manifest entry is an error:
// naming a folder that holds nothing is almost always a wrong path, and an
// empty section would hide that.
func Load(dir string) (*Set, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	entries, err := readManifest(dir)
	if err != nil {
		return nil, err
	}

	set := &Set{}
	bySlug := map[string]*Route{}
	get := func(slug string) *Route {
		if r, ok := bySlug[slug]; ok {
			return r
		}
		r := &Route{Slug: slug}
		bySlug[slug] = r
		return r
	}
	claimed := map[string]string{}
	for _, e := range entries {
		slug := e.Slug
		if slug == "" {
			slug = Slugify(e.Route)
			// Two different routes can slugify alike ("/" and "/index").
			// Keep them apart so one does not overwrite the other's errors.
			base := slug
			for n := 2; slug != "" && claimed[slug] != "" && claimed[slug] != e.Route; n++ {
				slug = fmt.Sprintf("%s-%d", base, n)
			}
			if slug != "" {
				claimed[slug] = e.Route
			}
		}
		if slug == "" {
			continue
		}
		r := get(slug)
		r.Route, r.Viewport = e.Route, e.Viewport
		r.ConsoleErrors, r.FailedRequests = e.ConsoleErrors, e.FailedRequests
	}

	// Later reads overwrite earlier ones, so the order here is the precedence:
	// a top-level picture is the after side until after/ says otherwise.
	for _, src := range []struct {
		sub    string
		before bool
	}{{"", false}, {"before", true}, {"after", false}} {
		files, err := pngs(filepath.Join(dir, src.sub))
		if err != nil {
			return nil, err
		}
		for _, name := range files {
			path := filepath.Join(dir, src.sub, name)
			slug := strings.TrimSuffix(name, filepath.Ext(name))
			buf, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			if len(buf) > MaxImageBytes {
				set.Skipped = append(set.Skipped, fmt.Sprintf("%s is %d MiB, over the %d MiB limit",
					filepath.ToSlash(filepath.Join(src.sub, name)), len(buf)>>20, MaxImageBytes>>20))
				continue
			}
			r := get(slug)
			if src.before {
				r.Before = buf
			} else {
				r.After = buf
			}
		}
	}

	for _, r := range bySlug {
		set.Routes = append(set.Routes, *r)
	}
	sort.Slice(set.Routes, func(i, j int) bool { return set.Routes[i].Slug < set.Routes[j].Slug })
	if len(set.Routes) == 0 && len(set.Skipped) == 0 {
		return nil, fmt.Errorf("%s holds no .png files and no manifest.json routes", dir)
	}
	return set, nil
}

// readManifest accepts {"routes": [...]} or a bare array. A missing file is
// no manifest; a broken one is an error, since the errors it lists are the
// part a reviewer would most want and a silent skip would drop them.
func readManifest(dir string) ([]manifestEntry, error) {
	buf, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var wrapped struct {
		Routes []manifestEntry `json:"routes"`
	}
	if err := json.Unmarshal(buf, &wrapped); err == nil {
		return wrapped.Routes, nil
	}
	var bare []manifestEntry
	if err := json.Unmarshal(buf, &bare); err != nil {
		return nil, fmt.Errorf("manifest.json: %w", err)
	}
	return bare, nil
}

// pngs lists the .png files directly in dir. A missing directory has none.
func pngs(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".png") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Slugify turns a route like "/settings/profile" into "settings-profile",
// the file name callers are expected to use. The root route is "index".
func Slugify(route string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(route) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" && route != "" {
		return "index"
	}
	return out
}

// Errors is the number of console errors and failed requests across routes.
func (s *Set) Errors() int {
	n := 0
	for _, r := range s.Routes {
		n += len(r.ConsoleErrors) + len(r.FailedRequests)
	}
	return n
}
