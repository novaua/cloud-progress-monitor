package monitor

import (
	"testing"
	"time"
)

// What is used never gets less: not when a machine is deleted, not when it
// is forgotten, not after a restart.
func TestSpent(t *testing.T) {
	r := newRig(t)
	check := func(what string, want float64, complete bool) {
		t.Helper()
		if s := r.Snapshot(); !near(s.Spent, want) || s.SpentComplete != complete {
			t.Fatalf("%s: %v %v, want %v %v", what, s.Spent, s.SpentComplete, want, complete)
		}
	}
	empty := func(d time.Duration) {
		t.Helper()
		r.f.instances = nil
		r.at = r.at.Add(d)
		r.Poll(t.Context())
	}
	r.step(0, "RUNNING")
	check("new", 0, true)
	r.step(24*time.Hour, "RUNNING")
	check("a day", 6.99, true)
	empty(time.Minute)
	check("missing in the list", 6.99, false)
	r.step(0, "RUNNING")
	check("back again", 6.99, true)
	r.step(0, "TERMINATED")
	empty(time.Hour)
	check("deleted", 6.99, true)
	empty(forget)
	if r.usage["win"] != nil || r.usage[gone] == nil {
		t.Fatalf("not forgotten: %v", r.usage)
	}
	check("forgotten", 6.99, true)
	r.restart()
	empty(2 * forget)
	check("long after", 6.99, true)
	r.step(0, "RUNNING")
	r.step(24*time.Hour, "RUNNING")
	check("another machine", 2*6.99, true)
	empty(2 * forget) // nobody saw it end
	check("both forgotten", 2*6.99, false)
	r.restart()
	empty(0)
	check("restarted", 2*6.99, false)
}
