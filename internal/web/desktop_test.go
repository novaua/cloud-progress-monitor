package web

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

func TestDesktop(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("dev-pc", "RUNNING", 2, 16, 256)
	answers := true
	r.mon.Probe = func(context.Context, string) bool { return answers }
	r.mon.Poll(t.Context())
	r.snap = r.mon.Snapshot()
	page, form := "/desktop?machine="+control.Key(id), url.Values{"machine": {control.Key(id)}}
	secret := func(b string) bool { return strings.Contains(html.UnescapeString(b), ocitest.Password) }

	if w := r.do("GET", page, nil); w.Code != 303 {
		t.Errorf("open without a login: %d", w.Code)
	}
	if w := r.do("POST", "/desktop/password", form); w.Code != 303 || secret(w.Body.String()) {
		t.Errorf("password without a login: %d", w.Code)
	}
	r.login(password)
	if b := r.do("GET", "/", nil).Body.String(); !strings.Contains(b, page) || secret(b) {
		t.Errorf("no link, or the password is there:\n%s", b)
	}
	w := r.do("GET", page, nil)
	b := w.Body.String()
	for _, want := range []string{"ssh -N -L 127.0.0.1:33010:10.0.1.10:3389 me@bridge.example", ">127.0.0.1:33010<", "Show the initial password", "ready for Remote Desktop"} {
		if !strings.Contains(b, want) {
			t.Errorf("%q is missing in\n%s", want, b)
		}
	}
	if w.Code != 200 || secret(b) || strings.Contains(b, id) {
		t.Errorf("%d: the password or the ID is shown without a click:\n%s", w.Code, b)
	}

	if w := r.do("POST", "/desktop/password", form, func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") }); w.Code != 403 {
		t.Errorf("another site can ask for the password: %d", w.Code)
	}
	if w := r.do("GET", "/desktop/password?"+form.Encode(), nil); w.Code != 405 {
		t.Errorf("GET /desktop/password: %d", w.Code)
	}
	w = r.do("POST", "/desktop/password", form)
	b = w.Body.String()
	if w.Code != 200 || !secret(b) || strings.Contains(b, ocitest.Password) || !strings.Contains(b, ">"+ocitest.User+"<") {
		t.Errorf("%d: no password, or not escaped:\n%s", w.Code, b)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Refresh") != "" {
		t.Errorf("headers %v", w.Header())
	}
	if b := r.do("GET", page, nil).Body.String(); secret(b) {
		t.Error("the password stays on the page")
	}

	// It is in no log and no file.
	if !strings.Contains(r.logs.String(), "initial password shown") || strings.Contains(r.logs.String(), "Sim<") {
		t.Errorf("log:\n%s", r.logs.String())
	}
	files, _ := filepath.Glob(filepath.Join(r.dir, "*"))
	if len(files) == 0 {
		t.Error("no state file to look into")
	}
	for _, f := range files {
		if data, err := os.ReadFile(f); err != nil || strings.Contains(string(data), "Sim") {
			t.Errorf("%s: %v, or it has the password", f, err)
		}
	}

	r.sim.Set(func(s *ocitest.Server) { s.NoPassword = true })
	if w := r.do("POST", "/desktop/password", form); w.Code != 502 || !strings.Contains(w.Body.String(), "Oracle gives no initial password") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := r.do("GET", "/desktop?machine=other", nil); w.Code != 404 {
		t.Errorf("unknown machine: %d", w.Code)
	}
	if b := r.do("GET", "/", nil).Body.String(); !strings.Contains(b, "Ready for Remote Desktop") {
		t.Errorf("the list doesn't say it is ready:\n%s", b)
	}
	answers = false
	r.mon.Poll(t.Context())
	r.snap = r.mon.Snapshot()
	for p, want := range map[string]string{"/": "Windows is starting", page: "Windows is starting"} {
		if b := r.do("GET", p, nil).Body.String(); !strings.Contains(b, want) || strings.Contains(strings.ToLower(b), "ready for remote desktop") {
			t.Errorf("%s: no %q in\n%s", p, want, b)
		}
	}
	r.snap.Machines[0].Desktop = monitor.DesktopSilent
	if b := r.do("GET", "/", nil).Body.String(); !strings.Contains(b, "No answer on port 3389") {
		t.Error(b)
	}
	r.sim.SetState("dev-pc", "STOPPED")
	r.mon.Poll(t.Context())
	if b := r.do("GET", page, nil).Body.String(); !strings.Contains(b, "This machine is STOPPED") {
		t.Error(b)
	}
	r.sim.SetState("dev-pc", "TERMINATED")
	r.mon.Poll(t.Context())
	for _, w := range []int{r.do("GET", page, nil).Code, r.do("POST", "/desktop/password", form).Code} {
		if w != 404 {
			t.Errorf("terminated: %d", w)
		}
	}
	// A new machine has no address yet.
	id = r.sim.Add("new-pc", "PROVISIONING", 2, 16, 256)
	r.mon.Poll(t.Context())
	if b := r.do("GET", "/desktop?machine="+control.Key(id), nil).Body.String(); !strings.Contains(b, "isn't known yet") && !strings.Contains(b, "isn&#39;t known yet") || strings.Contains(b, "ssh -N") {
		t.Error(b)
	}
}
