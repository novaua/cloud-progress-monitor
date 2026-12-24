package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFetchProblems(t *testing.T) {
	o := origin{t, t.TempDir()}
	o.git("init", "-q", "-b", "main")
	o.commit("first", map[string]string{"PROGRESS.md": "# P\nno such heading\n"})
	dir := filepath.Join(t.TempDir(), "projects")
	check := func(p Project, want string) {
		t.Helper()
		list := []Project{p}
		if err := Check(list, "/x"); err != nil {
			t.Fatal(err)
		}
		err := Fetch(t.Context(), dir, list)
		if s := Read(dir, list)[0]; want == "" && (err != nil || s.Err != "") || want != "" && (err == nil || !strings.Contains(s.Err, want)) {
			t.Errorf("%s: %v, report %q, want %q", p.Name, err, s.Err, want)
		}
	}
	check(Project{Name: "No tasks", URL: o.dir}, "")
	check(Project{Name: "No branch", URL: o.dir, Branch: "none"}, "none")

	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	list := []Project{{Name: "No tasks", URL: o.dir}}
	if err := Check(list, "/x"); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(stopped, dir, list); err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Errorf("stopped: %v", err)
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Fetch(t.Context(), file, list); err == nil {
		t.Error("a file instead of the folder was accepted")
	}
}

func TestHeader(t *testing.T) {
	for text, want := range map[string]string{
		"---\nid: 'T1'\n---\n":           "T1",
		"\ufeff---\r\nid: \"T1\"\r\n---": "T1",
		"---\nid: T1 # note\n---":        "T1",
		"---\nid: # only a note\n---":    "",
		"---\n  id: T1\n#id: T2\nx\n---": "",
		"---\nid: T1\n":                  "", // it never ends
		"id: T1\n---\n":                  "",
		"":                               "",
	} {
		if got := header(text)["id"]; got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

func TestCountWithoutMilestone(t *testing.T) {
	var s Status
	s.count([]string{task("A", "task", "", "open", ""), task("B", "task", "", "open", "")})
	if len(s.Milestones) != 1 || s.Milestones[0] != (Milestone{Name: "none", Open: 2}) || s.Tasks[0].ID != "A" {
		t.Errorf("%+v", s)
	}
}
