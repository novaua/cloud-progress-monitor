package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

func TestResize(t *testing.T) {
	r := newRig(t)
	id, on := r.sim.Add("dev-pc", "STOPPED", 2, 16, 256), r.sim.Add("busy", "RUNNING", 1, 1, 50)
	r.mon.Poll(t.Context())
	r.snap = r.mon.Snapshot()
	page := "/resize?machine=" + control.Key(id)
	form := url.Values{"machine": {control.Key(id)}, "ocpus": {"3"}, "memory": {"24"}}
	if a, b := r.do("GET", page, nil).Code, r.do("POST", "/resize", form).Code; a != 303 || b != 303 {
		t.Errorf("without a login: %d %d", a, b)
	}
	r.login(password)
	has := func(b string, want ...string) {
		t.Helper()
		for _, s := range want {
			if !strings.Contains(b, s) {
				t.Errorf("%q is missing in\n%s", s, b)
			}
		}
	}
	list := r.do("GET", "/", nil).Body.String()
	if has(list, page); strings.Contains(list, "/resize?machine="+control.Key(on)) {
		t.Error("a running machine is offered")
	}
	b := r.do("GET", page, nil).Body.String()
	if has(b, "Resize dev-pc", "$6.99 per 24 h", `value="2"`, `value="16"`, `max="94"`); strings.Contains(b, id) {
		t.Error("the ID is shown")
	}
	w := r.do("POST", "/resize", url.Values{"machine": form["machine"], "ocpus": {"5"}, "memory": {"<b>"}})
	if has(w.Body.String(), "Memory must be", `value="5"`, `value="&lt;b&gt;"`); w.Code != 409 || opField.MatchString(w.Body.String()) {
		t.Errorf("wrong size: %d", w.Code)
	}
	w = r.do("GET", "/resize?machine="+control.Key(on), nil)
	if has(w.Body.String(), "Stop it first"); w.Code != 409 {
		t.Errorf("a running machine: %d", w.Code)
	}
	b = r.do("POST", "/resize", form).Body.String()
	has(b, "Resize dev-pc?", "2 OCPU, 16 GB now", "3 OCPU, 24 GB", "$6.99 per 24 h now", "$10.30 per 24 h", "stays stopped")
	if got := r.sim.Changes(); len(got) != 0 {
		t.Fatalf("too early: %v", got)
	}
	m := opField.FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no question")
	}
	has(r.do("POST", "/run", url.Values{"op": {m[1]}}).Body.String(), "Oracle is resizing dev-pc")
	if got := r.sim.Changes(); !slices.Equal(got, []string{"RESIZE dev-pc to 3 OCPU, 24 GB"}) {
		t.Error(got)
	}
}
