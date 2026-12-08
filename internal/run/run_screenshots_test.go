package run_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chrisophus/redline/internal/findings"
	"github.com/chrisophus/redline/internal/run"
)

func uiRepo(t *testing.T) *repo {
	r := newRepo(t)
	r.write("web/app.css", "a { color: red }\n")
	r.commit("init")
	r.git("checkout", "-b", "feature")
	r.write("web/app.css", "a { color: blue }\n")
	return r
}

func uiUnknown(rep findings.Report) *findings.Unknown {
	for i, u := range rep.Unknowns {
		if u.Substrate == "redline/ui" || strings.Contains(u.Reason, "screenshots") {
			return &rep.Unknowns[i]
		}
	}
	return nil
}

func TestWithoutScreenshotsTheUICheckIsStillUnbuilt(t *testing.T) {
	res := uiRepo(t).run(run.Options{Base: "main"})
	if u := uiUnknown(res.Report); u == nil || !strings.Contains(u.Reason, "not built") {
		t.Fatalf("unknowns = %+v", res.Report.Unknowns)
	}
	if res.Screenshots != nil || len(res.Report.Captures) != 0 {
		t.Error("captures appeared with no folder")
	}
}

func TestSuppliedScreenshotsReplaceTheUnbuiltUnknown(t *testing.T) {
	shots := t.TempDir()
	if err := os.WriteFile(filepath.Join(shots, "home.png"), []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest := `{"routes":[{"slug":"home","route":"/","consoleErrors":["boom"]}]}`
	if err := os.WriteFile(filepath.Join(shots, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	res := uiRepo(t).run(run.Options{Base: "main", Screenshots: shots})
	if u := uiUnknown(res.Report); u != nil {
		t.Errorf("the ui unknown is still reported: %+v", u)
	}
	caps := res.Report.Captures
	if len(caps) != 1 || caps[0].Route != "/" || !caps[0].After || caps[0].Before || caps[0].ConsoleErrors[0] != "boom" {
		t.Fatalf("captures = %+v", caps)
	}

	// The pictures survive a save and load, so a re-render keeps them.
	out := t.TempDir()
	if err := run.SaveSession(out, res); err != nil {
		t.Fatal(err)
	}
	back, err := run.LoadSession(out)
	if err != nil {
		t.Fatal(err)
	}
	if back.Screenshots == nil || string(back.Screenshots.Routes[0].After) != "png" {
		t.Errorf("session lost the screenshots: %+v", back.Screenshots)
	}
}

func TestUnreadableScreenshotFolderIsAnUnknownNotAFailure(t *testing.T) {
	res := uiRepo(t).run(run.Options{Base: "main", Screenshots: filepath.Join(t.TempDir(), "nope")})
	var found bool
	for _, u := range res.Report.Unknowns {
		if u.Substrate == "redline/ui" && strings.Contains(u.Message, "could not be read") {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknowns = %+v", res.Report.Unknowns)
	}
}

func TestScreenshotsWithNoPictureKeepTheUnbuiltUnknown(t *testing.T) {
	shots := t.TempDir()
	manifest := `{"routes":[{"slug":"home","route":"/","consoleErrors":["boom"]}]}`
	if err := os.WriteFile(filepath.Join(shots, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	res := uiRepo(t).run(run.Options{Base: "main", Screenshots: shots})
	var found bool
	for _, u := range res.Report.Unknowns {
		if strings.Contains(u.Reason, "not built") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the unbuilt unknown was dropped: %+v", res.Report.Unknowns)
	}
}
