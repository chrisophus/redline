package screenshots

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTopLevelPicturesAreTheAfterSide(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "home.png", "H")
	write(t, dir, "settings.PNG", "S")
	write(t, dir, "notes.txt", "ignored")
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Routes) != 2 || set.Routes[0].Slug != "home" || string(set.Routes[0].After) != "H" || set.Routes[0].Before != nil {
		t.Fatalf("routes = %+v", set.Routes)
	}
}

func TestBeforeAndAfterFoldersPair(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "home.png", "top")
	write(t, dir, "before/home.png", "B")
	write(t, dir, "after/home.png", "A")
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := set.Routes[0]
	if len(set.Routes) != 1 || string(r.Before) != "B" || string(r.After) != "A" {
		t.Fatalf("route = %+v", r)
	}
}

func TestManifestAddsRouteViewportAndErrors(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "settings-profile.png", "P")
	write(t, dir, "manifest.json", `{"routes":[
	 {"slug":"settings-profile","route":"/settings/profile","viewport":"1280x720","consoleErrors":["TypeError: x"]},
	 {"route":"/checkout","failedRequests":["POST /api/pay 500"]}]}`)
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Routes) != 2 {
		t.Fatalf("routes = %+v", set.Routes)
	}
	co, pr := set.Routes[0], set.Routes[1]
	if co.Slug != "checkout" || co.After != nil || co.FailedRequests[0] != "POST /api/pay 500" {
		t.Errorf("manifest-only route = %+v", co)
	}
	if pr.Name() != "/settings/profile" || pr.Viewport != "1280x720" || len(pr.After) == 0 {
		t.Errorf("route = %+v", pr)
	}
	if set.Errors() != 2 {
		t.Errorf("Errors() = %d", set.Errors())
	}
}

func TestBareArrayManifestIsAccepted(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "manifest.json", `[{"route":"/","consoleErrors":["boom"]}]`)
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if set.Routes[0].Slug != "index" || set.Routes[0].ConsoleErrors[0] != "boom" {
		t.Fatalf("routes = %+v", set.Routes)
	}
}

func TestBrokenManifestAndEmptyFolderAreErrors(t *testing.T) {
	bad := t.TempDir()
	write(t, bad, "manifest.json", `{nope`)
	if _, err := Load(bad); err == nil || !strings.Contains(err.Error(), "manifest.json") {
		t.Errorf("broken manifest: err = %v", err)
	}
	if _, err := Load(t.TempDir()); err == nil {
		t.Error("empty folder: want an error")
	}
	if _, err := Load(filepath.Join(bad, "missing")); err == nil {
		t.Error("missing folder: want an error")
	}
	if _, err := Load(filepath.Join(bad, "manifest.json")); err == nil {
		t.Error("a file instead of a folder: want an error")
	}
}

func TestOversizePictureIsSkippedAndSaid(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "big.png", strings.Repeat("x", MaxImageBytes+1))
	write(t, dir, "ok.png", "ok")
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Routes) != 1 || set.Routes[0].Slug != "ok" || len(set.Skipped) != 1 {
		t.Fatalf("set = %+v", set)
	}
}

func TestRoutesWithAlikeSlugsStayApart(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "manifest.json", `[
		{"route":"/é","viewport":"a","consoleErrors":["one"]},
		{"route":"/日本","viewport":"b","consoleErrors":["two"]},
		{"route":"/","viewport":"c"},
		{"route":"/index","viewport":"d"}]`)
	set, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Routes) != 4 {
		t.Fatalf("routes = %+v", set.Routes)
	}
	if set.Errors() != 2 {
		t.Errorf("errors = %d, want 2", set.Errors())
	}
}

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"/é": "é", "/日本": "日本", "/?": "index",
		"/settings/profile": "settings-profile", "/": "index", "": "",
		"/a?b=1": "a-b-1", "/Users/:id/": "users-id",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}
