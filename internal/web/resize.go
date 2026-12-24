package web

import (
	"net/http"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

type resizeData struct {
	Op            *control.Op
	Err           string
	OCPUs, Memory string // as typed
}

func (s *server) resizeForm(w http.ResponseWriter, r *http.Request) {
	op, err := s.ctl.Resize(r.Context(), r.URL.Query().Get("machine"))
	if err != nil {
		s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
		return
	}
	s.render(w, http.StatusOK, "resize.html", resizeData{Op: op})
}

func (s *server) resizeCheck(w http.ResponseWriter, r *http.Request) {
	key, ocpus, memory := r.PostFormValue("machine"), r.PostFormValue("ocpus"), r.PostFormValue("memory")
	op, err := s.ctl.PrepareResize(r.Context(), key, ocpus, memory)
	if err == nil {
		s.render(w, http.StatusOK, "action.html", opData{Op: op})
		return
	}
	// The form again, unless the machine itself is the problem.
	if op, e := s.ctl.Resize(r.Context(), key); e == nil {
		s.render(w, http.StatusConflict, "resize.html", resizeData{Op: op, Err: err.Error(), OCPUs: ocpus, Memory: memory})
		return
	}
	s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
}
