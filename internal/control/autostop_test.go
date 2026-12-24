package control

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

type autoRig struct {
	*rig
	file, keep string
	id         string
}

func newAutoRig(t *testing.T) *autoRig {
	r := &autoRig{rig: newRig(t), file: filepath.Join(t.TempDir(), "pc-1.json"), keep: filepath.Join(t.TempDir(), "keep.json")}
	r.at = r.at.Truncate(time.Second) // as the reports
	r.mon.SetClock(func() time.Time { return r.at })
	r.id = r.sim.Add("pc-1", "RUNNING", 2, 16, 256)
	r.sim.Add("other", "RUNNING", 2, 16, 256)
	r.order()
	return r
}

func (r *autoRig) order() {
	r.t.Helper()
	if err := r.SetAutoStop([]AutoStop{{Machine: "pc-1", After: 15, Activity: r.file}}, r.keep); err != nil {
		r.t.Fatal(err)
	}
}

func (r *autoRig) write(s string) {
	r.t.Helper()
	if err := os.WriteFile(r.file, []byte(s), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// pass lets minutes go by. report writes the activity file each time.
func (r *autoRig) pass(minutes int, report func()) {
	r.t.Helper()
	for i := range minutes {
		r.at = r.at.Add(time.Minute)
		report()
		if i%4 == 0 { // often enough, and polling is slow
			r.mon.Poll(r.t.Context())
		}
		r.CheckAutoStop(r.t.Context())
	}
}

func (r *autoRig) says(busy bool, why string) func() {
	return func() {
		r.write(fmt.Sprintf(`{"checked":%q,"busy":%v,"why":%q}`, r.at.Format(time.RFC3339), busy, why))
	}
}

const stopped = "SOFTSTOP pc-1"

func TestAutoStop(t *testing.T) {
	r := newAutoRig(t)
	r.pass(30, r.says(true, "a job"))
	r.pass(15, r.says(false, "no job"))
	r.changes()
	m, _ := only(r.mon.Snapshot().Machines, "pc-1")
	if a, ok := r.AutoStatus(m); !ok || !a.Idle || a.For != 14*time.Minute || a.Why != "no job" {
		t.Errorf("%+v %v", a, ok)
	}
	r.pass(1, r.says(false, "no job"))
	r.changes(stopped)
	if l := r.Recent(1); l[0].Action != "stop" || l[0].Result != "done" || l[0].Detail != "by itself, idle for 15 min: no job" {
		t.Errorf("log %+v", l)
	}
	r.pass(60, r.says(false, "no job")) // it is stopping, then stopped
	r.sim.SetState("pc-1", "STOPPED")
	r.pass(60, r.says(false, "no job"))
	r.changes(stopped)

	// Started again by hand: the time counts anew.
	r.sim.SetState("pc-1", "RUNNING")
	r.pass(15, r.says(false, "no job"))
	r.changes(stopped)
	r.pass(1, r.says(false, "no job"))
	r.changes(stopped, stopped)
}

// Work in between makes the time count anew.
func TestAutoStopBusyBetween(t *testing.T) {
	r := newAutoRig(t)
	for range 4 {
		r.pass(14, r.says(false, ""))
		r.pass(1, r.says(true, ""))
	}
	r.changes()
}

// Whatever isn't known for sure means no stop.
func TestAutoStopNotKnown(t *testing.T) {
	for name, report := range map[string]func(r *autoRig){
		"no file":     func(r *autoRig) {},
		"empty":       func(r *autoRig) { r.write("") },
		"half":        func(r *autoRig) { r.write(`{"checked":"2026-12-24T`) },
		"no busy":     func(r *autoRig) { r.write(fmt.Sprintf(`{"checked":%q}`, r.at.Format(time.RFC3339))) },
		"no time":     func(r *autoRig) { r.write(`{"busy":false}`) },
		"old":         func(r *autoRig) { r.write(`{"checked":"2026-01-01T00:00:00Z","busy":false}`) },
		"future":      func(r *autoRig) { r.write(`{"checked":"2099-01-01T00:00:00Z","busy":false}`) },
		"same name":   func(r *autoRig) { r.says(false, "")() },
		"own machine": func(r *autoRig) { r.says(false, "")() },
		"unknown own": func(r *autoRig) { r.says(false, "")() },
		"no list":     func(r *autoRig) { r.says(false, "")() },
	} {
		t.Run(name, func(t *testing.T) {
			r := newAutoRig(t)
			switch name {
			case "same name":
				r.sim.Add("pc-1", "RUNNING", 1, 1, 50)
			case "own machine":
				r.self = r.id
			case "unknown own":
				r.err = fmt.Errorf("no answer")
			case "no list":
				r.pass(1, func() {})
				r.sim.Set(func(s *ocitest.Server) { s.ListFails = true })
			}
			r.pass(40, func() { report(r) })
			r.changes()
		})
	}
}

// A report that stops coming ends the idle time.
func TestAutoStopReportEnds(t *testing.T) {
	r := newAutoRig(t)
	r.pass(12, r.says(false, ""))
	r.pass(40, func() {})
	r.changes()
	r.pass(15, r.says(false, ""))
	r.changes()
	r.pass(1, r.says(false, ""))
	r.changes(stopped)
}

func TestKeepOn(t *testing.T) {
	r := newAutoRig(t)
	idle := r.says(false, "")
	r.pass(10, idle)
	key := Key(r.id)
	for _, hours := range []int{-1, 25} {
		if r.KeepOn(key, hours) == nil {
			t.Errorf("%d hours accepted", hours)
		}
	}
	m, _ := only(r.mon.Snapshot().Machines, "other")
	if err := r.KeepOn(Key(m.ID), 4); err == nil || !strings.Contains(err.Error(), "isn't stopped by itself") {
		t.Errorf("another machine: %v", err)
	}
	if err := r.KeepOn(key, 4); err != nil {
		t.Fatal(err)
	}
	r.pass(120, idle)
	r.order() // the program starts again
	r.pass(134, idle)
	r.changes()
	r.pass(1, idle)
	r.changes(stopped)

	r.sim.SetState("pc-1", "RUNNING")
	r.pass(1, idle)
	if err := r.KeepOn(key, 12); err != nil {
		t.Fatal(err)
	}
	r.pass(60, idle)
	if err := r.KeepOn(key, 0); err != nil {
		t.Fatal(err)
	}
	r.pass(14, idle)
	r.changes(stopped)
	r.pass(1, idle)
	r.changes(stopped, stopped)

	os.WriteFile(r.keep, []byte("{broken"), 0o600)
	if r.SetAutoStop(nil, r.keep) == nil {
		t.Error("a broken file was accepted")
	}
}

// Oracle refuses: not again every minute.
func TestAutoStopRefused(t *testing.T) {
	r := newAutoRig(t)
	r.pass(1, r.says(false, ""))
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = http.StatusConflict })
	r.pass(25, r.says(false, ""))
	n := 0
	for _, e := range r.Recent(50) {
		if e.Result == "refused" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("tried %d times in 11 minutes", n)
	}
}

// Stopped and started again between two checks: idle time counts anew.
func TestAutoStopQuickRestart(t *testing.T) {
	r := newAutoRig(t)
	idle := r.says(false, "")
	r.pass(14, idle)
	r.sim.SetState("pc-1", "STOPPED")
	r.mon.Poll(t.Context())
	r.at = r.at.Add(20 * time.Second)
	r.sim.SetState("pc-1", "RUNNING")
	r.mon.Poll(t.Context())
	r.pass(14, idle)
	r.changes()
	r.pass(2, idle)
	r.changes(stopped)
}
