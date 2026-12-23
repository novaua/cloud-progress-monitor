package projects

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type origin struct {
	t   *testing.T
	dir string
}

func (o origin) git(args ...string) {
	o.t.Helper()
	c := exec.Command("git", args...)
	c.Dir = o.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@example.invalid",
		"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@example.invalid")
	if out, err := c.CombinedOutput(); err != nil {
		o.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (o origin) commit(message string, files map[string]string) {
	o.t.Helper()
	for name, text := range files {
		p := filepath.Join(o.dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			o.t.Fatal(err)
		}
	}
	o.git("add", "-A")
	o.git("commit", "-q", "--allow-empty", "-m", message)
}

func task(id, kind, milestone, status, more string) string {
	return "---\nid: " + id + "\ntype: " + kind + "    # a comment\ntitle: Title of " + id + "\nmilestone: " + milestone + "\nstatus: " + status + "\n" + more + "---\n\n# text\nstatus: done\n"
}

func TestFetch(t *testing.T) {
	o := origin{t, t.TempDir()}
	o.git("init", "-q", "-b", "main")
	o.commit("first", map[string]string{
		".task/README.md":       "# Tasks\n```yaml\n---\nid: X\nstatus: open\n---\n```\n",
		".task/archive/T1-a.md": task("T1", "task", "v0.1", "done", ""),
		".task/archive/T2-b.md": task("T2", "task", "v0.1", "dropped", ""),
		".task/open/E1.md":      task("E1", "epic", "v0.1", "open", ""),
		".task/open/T3.md":      task("T3", "task", "v0.2", "open", "priority: high\n"),
		".task/open/B1.md":      task("B1", "bug", "v0.1", "in-progress", ""),
		".task/open/T4.md":      strings.ReplaceAll(task("T4", "task", "v0.2", "needs-discussion", ""), "\n", "\r\n"),
		".task/open/T5.md":      task("T5", "task", "v0.2", "someday", ""),
		".task/open/T6.md":      strings.Repeat("x", maxFile+1),
		"PROGRESS.md":           "# P\n## Next steps, old\nno\n### Next\n\n1. **One** <b>\n```\n# not a heading\n```\n#### Detail\n2. Two\u202e\n### Later\nno\n",
	})
	os.Symlink("/etc/passwd", filepath.Join(o.dir, ".task/open/link.md"))
	o.commit("a link", nil)
	o.git("branch", "merged")
	o.git("checkout", "-q", "-b", "task/T3")
	o.commit("work on T3", nil)
	o.git("checkout", "-q", "main")

	dir := filepath.Join(t.TempDir(), "projects")
	list := []Project{{Name: "Demo", URL: o.dir}, {Name: "Gone", URL: "/no/such/repository"}}
	if err := Check(list, "/x"); err != nil {
		t.Fatal(err)
	}
	if s := Read(dir, list); len(s) != 2 || s[0].Err != "It hasn't been read yet." {
		t.Errorf("before: %+v", s)
	}
	if err := Fetch(t.Context(), dir, list); err == nil || !strings.Contains(err.Error(), "Gone") || strings.Contains(err.Error(), "Demo") {
		t.Errorf("errors: %v", err)
	}
	all := Read(dir, list)
	if all[1].Err == "" || !all[1].Read.IsZero() {
		t.Errorf("gone: %+v", all[1])
	}
	s := all[0]
	if s.Err != "" || s.Read.IsZero() || s.Total != (Milestone{Done: 1, Active: 1, Waiting: 1, Open: 1}) {
		t.Fatalf("%+v", s)
	}
	if want := []Milestone{{Name: "v0.1", Done: 1, Active: 1}, {Name: "v0.2", Waiting: 1, Open: 1}}; !slices.Equal(s.Milestones, want) {
		t.Errorf("milestones %+v", s.Milestones)
	}
	if want := []Task{{"B1", "Title of B1", "v0.1", "in-progress", ""}, {"T4", "Title of T4", "v0.2", "needs-discussion", ""},
		{"T3", "Title of T3", "v0.2", "open", "high"}}; !slices.Equal(s.Tasks, want) {
		t.Errorf("tasks %+v", s.Tasks)
	}
	if s.Next != "1. **One** <b>\n```\n# not a heading\n```\n#### Detail\n2. Two" {
		t.Errorf("next %q", s.Next)
	}
	if len(s.Commits) != 2 || s.Commits[0].Text != "a link" || s.Commits[0].Time.IsZero() {
		t.Errorf("commits %+v", s.Commits)
	}
	if len(s.Branches) != 1 || s.Branches[0].Name != "task/T3" || s.Branches[0].Text != "work on T3" {
		t.Errorf("branches %+v", s.Branches)
	}
	if len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "1 task files have a status") {
		t.Errorf("warnings %v", s.Warnings)
	}

	// A rewritten, merged and deleted branch is followed.
	o.git("branch", "-D", "task/T3")
	o.git("commit", "-q", "--amend", "--allow-empty", "-m", "rewritten")
	if err := Fetch(t.Context(), dir, list[:1]); err != nil {
		t.Fatal(err)
	}
	s = Read(dir, list)[0]
	if s.Commits[0].Text != "rewritten" || slices.ContainsFunc(s.Branches, func(c Commit) bool { return c.Name == "task/T3" }) {
		t.Errorf("not followed: %+v", s)
	}
	// Unreachable: the old data stays, with the error.
	os.Rename(filepath.Join(o.dir, ".git"), filepath.Join(o.dir, "away"))
	if err := Fetch(t.Context(), dir, list[:1]); err == nil {
		t.Error("no error")
	}
	if n := Read(dir, list)[0]; n.Err == "" || !n.Read.Equal(s.Read) || n.Total != s.Total {
		t.Errorf("old data lost: %+v", n)
	}
	os.WriteFile(reportFile(dir, list[0]), []byte("{"), 0o600)
	if n := Read(dir, list)[0]; !strings.Contains(n.Err, "can't be read") {
		t.Errorf("broken report: %+v", n)
	}
}

func TestCheck(t *testing.T) {
	good := []Project{{Name: "a", URL: "git@git.example:me/a.git", Key: "projects/a"}, {Name: "b", URL: "https://git.example/me/b", Branch: "dev/x"},
		{Name: "c", URL: "ssh://git@git.example:22/c.git"}}
	if err := Check(good, "/etc/x"); err != nil || good[0].Key != "/etc/x/projects/a" || good[0].Branch != "main" || good[1].Branch != "dev/x" {
		t.Errorf("%+v %v", good, err)
	}
	ok := Project{Name: "a", URL: "https://git.example/a"}
	for name, change := range map[string]func(*Project){
		"no name":  func(p *Project) { p.Name = "" },
		"helper":   func(p *Project) { p.URL = "ext::sh -c x" },
		"option":   func(p *Project) { p.URL = "--upload-pack=x" },
		"host":     func(p *Project) { p.URL = "ssh://-oProxyCommand=x/a" },
		"password": func(p *Project) { p.URL = "https://me:secret@git.example/a" },
		"branch":   func(p *Project) { p.Branch = "-x" },
		"range":    func(p *Project) { p.Branch = "a..b" },
		"tasks":    func(p *Project) { p.Tasks = "../x" },
		"magic":    func(p *Project) { p.Progress = ":(glob)*" },
		"key":      func(p *Project) { p.Key = "a b;c" },
	} {
		p := ok
		change(&p)
		if err := Check([]Project{p}, "/etc/x"); err == nil || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if Check([]Project{ok, ok}, "/etc/x") == nil {
		t.Error("a name used twice was accepted")
	}
}
