package web

import (
	"net/http"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

type deleteData struct {
	Op   *control.Op
	Err  string
	Disk string // as chosen
}

func (s *server) deleteForm(w http.ResponseWriter, r *http.Request) {
	op, err := s.ctl.Delete(r.Context(), r.URL.Query().Get("machine"))
	if err != nil {
		s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
		return
	}
	s.render(w, http.StatusOK, "delete.html", deleteData{Op: op})
}

func (s *server) deleteCheck(w http.ResponseWriter, r *http.Request) {
	key, disk := r.PostFormValue("machine"), r.PostFormValue("disk")
	op, err := s.ctl.PrepareDelete(r.Context(), key, r.PostFormValue("name"), disk)
	if err == nil {
		s.render(w, http.StatusOK, "action.html", opData{Op: op})
		return
	}
	// The form again, unless the machine itself is the problem.
	if op, e := s.ctl.Delete(r.Context(), key); e == nil {
		s.render(w, http.StatusConflict, "delete.html", deleteData{Op: op, Err: err.Error(), Disk: disk})
		return
	}
	s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
}
