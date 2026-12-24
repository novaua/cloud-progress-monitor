package web

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
)

func TestKeepOn(t *testing.T) {
	r := newRig(t)
	id, other := r.sim.Add("pc-1", "RUNNING", 2, 16, 256), r.sim.Add("other", "RUNNING", 1, 1, 50)
	r.mon.Poll(t.Context())
	r.snap = r.mon.Snapshot()
	file := filepath.Join(r.dir, "pc-1.json")
	if err := r.s.ctl.SetAutoStop([]control.AutoStop{{Machine: "pc-1", After: 15, Activity: file}}, filepath.Join(r.dir, "keep.json"), time.Minute); err != nil {
		t.Fatal(err)
	}
	form := url.Values{"machine": {control.Key(id)}, "hours": {"4"}}
	if w := r.do("POST", "/keep", form); w.Code != 303 {
		t.Fatal(w.Code)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "keep.json")); err == nil {
		t.Fatal("kept on without a login")
	}
	r.login(password)
	page := func() string { return r.do("GET", "/", nil).Body.String() }
	if b := page(); strings.Count(b, `action="/keep"`) != 1 || !strings.Contains(b, "Stops by itself after 15 min idle") {
		t.Errorf("the offer:\n%s", b)
	}
	if w := r.do("POST", "/keep", form); w.Code != 303 {
		t.Fatal(w.Body)
	}
	if b := page(); !strings.Contains(b, "Kept on until") || !strings.Contains(b, "Don&#39;t keep on") && !strings.Contains(b, "Don't keep on") {
		t.Errorf("kept:\n%s", b)
	}
	form.Set("hours", "0")
	if r.do("POST", "/keep", form); strings.Contains(page(), "Kept on until") {
		t.Error("still kept")
	}
	for _, bad := range []url.Values{{"machine": {control.Key(id)}, "hours": {"x"}}, {"machine": {control.Key(other)}, "hours": {"4"}}, {"machine": {"no"}, "hours": {"4"}}} {
		if w := r.do("POST", "/keep", bad); w.Code != 409 {
			t.Errorf("%v: %d", bad, w.Code)
		}
	}

	// What the check found, also from the activity file, which isn't trusted.
	os.WriteFile(file, fmt.Appendf(nil, `{"checked":%q,"busy":false,"why":"<b>no job"}`, time.Now().Format(time.RFC3339)), 0o600)
	r.s.ctl.CheckAutoStop(t.Context())
	if b := page(); !strings.Contains(b, "Idle for 0 s: &lt;b&gt;no job") {
		t.Errorf("idle:\n%s", b)
	}
	os.Remove(file)
	r.s.ctl.CheckAutoStop(t.Context())
	if b := page(); !strings.Contains(b, "Doesn't stop by itself now: nothing reports its activity") {
		t.Errorf("not known:\n%s", b)
	}
	if got := r.sim.Changes(); len(got) != 0 {
		t.Error(got)
	}
}
