package web

import (
	"context"
	"net/http"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

func (s *server) need(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.loggedIn(r) {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		h(w, r)
	}
}

type opData struct {
	Op     *control.Op
	Result *control.Result // nil: the question
	Err    string
}

func (s *server) confirm(w http.ResponseWriter, r *http.Request) {
	op, err := s.ctl.Prepare(r.Context(), r.PostFormValue("action"), r.PostFormValue("machine"))
	if err != nil {
		s.render(w, http.StatusConflict, "action.html", opData{Err: err.Error()})
		return
	}
	s.render(w, http.StatusOK, "action.html", opData{Op: op})
}

func (s *server) run(w http.ResponseWriter, r *http.Request) {
	// A closed browser must not cut off a change halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 90*time.Second)
	defer cancel()
	op, res := s.ctl.Run(ctx, r.PostFormValue("op"))
	s.render(w, http.StatusOK, "action.html", opData{Op: &op, Result: &res})
}

type createData struct {
	Form    control.Form
	Choices control.Choices
	Systems []control.System
	Shapes  []control.Shape
	Errors  []string
	Op      *control.Op
	Max     float64
}

func (s *server) createForm(w http.ResponseWriter, r *http.Request) {
	f := control.Presets[0].Form
	for _, p := range control.Presets {
		if p.Key == r.URL.Query().Get("preset") {
			f = p.Form
		}
	}
	s.create(w, r, createData{Form: f})
}

func (s *server) createCheck(w http.ResponseWriter, r *http.Request) {
	v := r.PostFormValue
	d := createData{Form: control.Form{Name: v("name"), System: v("system"), Shape: v("shape"), OCPUs: v("ocpus"),
		MemoryGB: v("memory"), DiskGB: v("disk"), Subnet: v("subnet"), Domain: v("domain"), PublicIP: v("public") != ""}}
	d.Op, d.Errors = s.ctl.PrepareCreate(r.Context(), d.Form)
	s.create(w, r, d)
}

func (s *server) create(w http.ResponseWriter, r *http.Request, d createData) {
	var err error
	if d.Choices, err = s.ctl.Choices(r.Context()); err != nil {
		d.Errors = append(d.Errors, "The networks can't be read: "+err.Error())
	}
	d.Systems, d.Shapes, d.Max = control.Systems, control.Shapes, s.ctl.MaxPerDay()
	s.render(w, http.StatusOK, "create.html", d)
}
