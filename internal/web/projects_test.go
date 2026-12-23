package web

import (
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/projects"
)

func TestProjects(t *testing.T) {
	r := newRig(t)
	page := "/project?project=" + control.Key("Demo <1>")
	r.projects = []projects.Status{
		{Name: "Demo <1>", Read: r.at, Total: projects.Milestone{Done: 3, Open: 1}, Milestones: []projects.Milestone{{Name: "v0.1", Done: 3, Open: 1}},
			Tasks: []projects.Task{{ID: "T4", Title: "<i>four</i>", Milestone: "v0.1", Status: "open", Priority: "high"}}, Next: "1. <script>x</script>\n2. two",
			Commits:  []projects.Commit{{Name: "abc123", Time: r.at.Add(-time.Hour), Text: "newest & best"}},
			Branches: []projects.Commit{{Name: "task/T4", Time: r.at.Add(-time.Hour), Text: "work"}}},
		{Name: "Other", Err: "It hasn't been read yet."}}
	if w := r.do("GET", page, nil); w.Code != 303 {
		t.Errorf("open without a login: %d", w.Code)
	}
	r.login(password)
	check := func(path string, want ...string) {
		t.Helper()
		b := r.do("GET", path, nil).Body.String()
		for _, s := range want {
			if !strings.Contains(b, s) {
				t.Errorf("%s: %q is missing in\n%s", path, s, b)
			}
		}
		if strings.Contains(b, "<script>") || strings.Contains(b, "<i>") {
			t.Errorf("%s: not escaped", path)
		}
	}
	// Also while Oracle can't be read.
	check("/", page, "Demo &lt;1&gt;", "3 of 4 tasks done", "Other", "been read yet")
	check(page, "<strong>3 of 4</strong>", `value="3" max="4"`, "&lt;script&gt;", "T4", "high priority", "task/T4", "newest &amp; best", "1 h 0 min ago")
	r.at = r.at.Add(projectStale + time.Minute)
	check("/", "old")
	check(page, "This is old: it was read 31 min ago")
	r.projects[0].Err = "git fetch: no route"
	check(page, "no route", "as of 2026-12-23 12:00 UTC", "3 of 4")
	if w := r.do("GET", "/project?project=other", nil); w.Code != 404 {
		t.Errorf("unknown project: %d", w.Code)
	}
	r.projects = nil
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, "Projects") {
		t.Error("a heading without projects")
	}
}
