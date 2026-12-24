package web

import (
	"net/http"
	"strconv"
)

// keep has a machine stay on that would be stopped by itself.
func (s *server) keep(w http.ResponseWriter, r *http.Request) {
	hours, err := strconv.Atoi(r.PostFormValue("hours"))
	if err != nil {
		hours = -1
	}
	if err := s.ctl.KeepOn(r.PostFormValue("machine"), hours); err != nil {
		s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
