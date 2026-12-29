package control

import (
	"strings"
	"testing"
	"time"
)

// Drives count for the limit per day, and a list that can't be read refuses
// what costs more, but never what saves money.
func TestDrivesInTheLimit(t *testing.T) {
	r := newRig(t)
	on, off := r.sim.Add("on", "RUNNING", 2, 16, 256), r.sim.Add("off", "STOPPED", 2, 16, 256)
	r.sim.AddDrive("data", "on", 200, time.Now())
	r.mon.Poll(t.Context())
	op := r.prepare("start", off)
	if !near(op.Before, 7.6327) || !near(op.After, 14.2567) {
		t.Errorf("%v to %v", op.Before, op.After)
	}
	r.sim.AddDrive("huge", "", 32000, time.Now()) // about 45 a day
	r.mon.Poll(t.Context())
	r.refused("start", off, "over your limit")
	r.sim.AddDrive("odd", "", 0, time.Now())
	r.mon.Poll(t.Context())
	r.refused("start", off, "price of the drive odd isn't known")
	r.prepare("stop", on)

	r = newRig(t)
	on, off = r.sim.Add("on", "RUNNING", 2, 16, 256), r.sim.Add("off", "STOPPED", 2, 16, 256)
	r.sim.NoDrives = true
	r.mon.Poll(t.Context())
	r.refused("start", off, "list of drives can't be read")
	if _, res := r.Run(t.Context(), r.prepare("stop", on).Token); !res.OK {
		t.Errorf("a stop waits for the drives: %+v", res)
	}
}

// A kept disk goes on costing money: the question says so, and the list
// shows it afterwards.
func TestKeptDiskCosts(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("pc", "STOPPED", 2, 16, 256)
	r.mon.Poll(t.Context())
	op := r.prepareDelete(id, "pc", KeepDisk)
	if !near(op.Before, 0.36) || !near(op.After, 0.36) {
		t.Errorf("kept: %v to %v", op.Before, op.After)
	}
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Fatalf("%+v", res)
	}
	r.sim.SetState("pc", "TERMINATED")
	r.mon.Poll(t.Context())
	d := r.mon.Snapshot().Drives
	if len(d) != 1 || !d[0].Boot || !strings.HasPrefix(d[0].Name, "pc") || !near(d[0].PerDay, 0.36) {
		t.Errorf("%+v", d)
	}
}
