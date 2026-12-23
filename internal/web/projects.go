package web

import (
	"net/http"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/projects"
)

// A report is read every few minutes; one older than this is shown as old.
const projectStale = 30 * time.Minute

type projectData struct {
	projects.Status
	Old bool
}

func (s *server) projectList() []projectData {
	var out []projectData
	for _, p := range s.projects() {
		out = append(out, projectData{p, !p.Read.IsZero() && s.now().Sub(p.Read) > projectStale})
	}
	return out
}

func (s *server) project(w http.ResponseWriter, r *http.Request) {
	for _, p := range s.projectList() {
		if control.Key(p.Name) == r.URL.Query().Get("project") {
			s.render(w, http.StatusOK, "project.html", p)
			return
		}
	}
	s.render(w, http.StatusNotFound, "action.html", opData{Err: "That project isn't in the config any more."})
}
