package web

import (
	"strings"
	"testing"
	"time"
)

func TestDrives(t *testing.T) {
	r := newRig(t)
	r.at = time.Now()
	r.login(password)
	r.sim.Add("dev-pc", "STOPPED", 2, 16, 256)
	page := func() string {
		r.mon.Poll(t.Context())
		r.snap = r.mon.Snapshot()
		return r.do("GET", "/", nil).Body.String()
	}
	if b := page(); strings.Contains(b, "<h2>Drives</h2>") || !strings.Contains(b, "<strong>$0.36</strong> per 24 h") {
		t.Errorf("without drives:\n%s", b)
	}
	r.sim.AddDrive("tests", "dev-pc", 200, time.Now())
	r.sim.AddDrive("<lost>", "", 100, time.Now())
	b := page()
	for _, want := range []string{"<h2>Drives</h2>", "<strong>tests</strong>", `data-label="Attached to">dev-pc<`, "200 GB", "$0.28",
		"&lt;lost&gt;", "nothing</strong>", "<strong>$0.79</strong> per 24 h"} { // 0.363 + 0.283 + 0.142
		if !strings.Contains(b, want) {
			t.Errorf("no %q in\n%s", want, b)
		}
	}
	if strings.Contains(b, "drive-tests") {
		t.Error("an ID is shown")
	}
	r.sim.NoDrives = true
	if b = page(); !strings.Contains(b, "The drives can't be read") || !strings.Contains(b, "<strong>at least $0.36</strong>") {
		t.Errorf("a total that looks complete:\n%s", b)
	}
	r.sim.NoDrives = false
	r.sim.AddDrive("odd", "", 0, time.Now())
	if b = page(); !strings.Contains(b, "<strong>at least $0.79</strong>") || !strings.Contains(b, "unknown") {
		t.Errorf("a drive without a price:\n%s", b)
	}
}
