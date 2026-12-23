package web

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

func TestDelete(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("dev-pc", "RUNNING", 2, 16, 256)
	r.mon.Poll(t.Context())
	r.snap = r.mon.Snapshot()
	page := "/delete?machine=" + control.Key(id)
	form := url.Values{"machine": {control.Key(id)}, "name": {"dev-pc"}, "disk": {"delete"}}
	if a, b := r.do("GET", page, nil).Code, r.do("POST", "/delete", form).Code; a != 303 || b != 303 {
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
	has(r.do("GET", "/", nil).Body.String(), page)
	b := r.do("GET", page, nil).Body.String()
	has(b, "Delete dev-pc", "256 GB", "$0.36 per 24 h")
	if strings.Contains(b, "checked") || strings.Contains(b, id) || opField.MatchString(b) {
		t.Errorf("a choice is made already, or the ID is shown:\n%s", b)
	}
	wrong := url.Values{"machine": form["machine"], "name": {"dev"}, "disk": {"keep"}}
	w := r.do("POST", "/delete", wrong)
	if has(w.Body.String(), "the machine&#39;s name", `value="keep" required checked`); w.Code != 409 || opField.MatchString(w.Body.String()) {
		t.Errorf("wrong name: %d", w.Code)
	}
	if w := r.do("POST", "/confirm", url.Values{"machine": form["machine"], "action": {"delete"}}); w.Code != 409 || opField.MatchString(w.Body.String()) {
		t.Errorf("deleted without the name: %d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/delete?machine=other", nil); w.Code != 409 {
		t.Errorf("unknown machine: %d", w.Code)
	}
	b = r.do("POST", "/delete", form).Body.String()
	has(b, "Delete dev-pc and its disk?", "$6.99 now", "<strong>$0.00</strong>")
	if got := r.sim.Changes(); len(got) != 0 {
		t.Fatalf("too early: %v", got)
	}
	m := opField.FindStringSubmatch(b)
	if m == nil {
		t.Fatal("no question")
	}
	has(r.do("POST", "/run", url.Values{"op": {m[1]}}).Body.String(), "Oracle is deleting dev-pc and its disk")
	if got := r.sim.Changes(); !slices.Equal(got, []string{"DELETE dev-pc with its disk"}) {
		t.Error(got)
	}
	r.snap = r.mon.Snapshot()
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, page) {
		t.Error("it can be deleted again")
	}
}
