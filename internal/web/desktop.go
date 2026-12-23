package web

import (
	"net/http"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

type desktopData struct {
	control.Desktop
	SSHHost string
	Login   *oci.Credentials // only in the answer to the click
	Err     string
}

func (s *server) desktop(w http.ResponseWriter, r *http.Request) {
	s.showDesktop(w, r.URL.Query().Get("machine"), nil, "", http.StatusOK)
}

func (s *server) desktopPassword(w http.ResponseWriter, r *http.Request) {
	key := r.PostFormValue("machine")
	login, err := s.ctl.InitialPassword(r.Context(), key)
	if err != nil {
		s.showDesktop(w, key, nil, err.Error(), http.StatusBadGateway)
		return
	}
	s.showDesktop(w, key, &login, "", http.StatusOK)
}

func (s *server) showDesktop(w http.ResponseWriter, key string, login *oci.Credentials, problem string, status int) {
	d, err := s.ctl.Desktop(key)
	if err != nil {
		s.render(w, http.StatusNotFound, "action.html", opData{Err: err.Error()})
		return
	}
	s.render(w, status, "desktop.html", desktopData{Desktop: d, SSHHost: s.sshHost, Login: login, Err: problem})
}
