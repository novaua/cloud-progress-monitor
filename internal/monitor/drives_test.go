package monitor

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

func drive(id, state string, sizeGB float64, created time.Time) oci.Volume {
	return oci.Volume{ID: id, Name: id, State: state, Created: created, SizeGB: sizeGB, VPUPerGB: 10}
}

// look polls after d, with the machine in this state.
func (r *rig) look(d time.Duration, state string) (Machine, map[string]Drive, Snapshot) {
	r.t.Helper()
	m, by := r.step(d, state), map[string]Drive{}
	s := r.Snapshot()
	for _, d := range s.Drives {
		by[d.ID] = d
	}
	return m, by, s
}

// 200 GB at 10 VPU are 0.2833 a day, 100 GB are 0.1417.
func TestDataDrives(t *testing.T) {
	r := newRig(t)
	r.f.data = []oci.Volume{drive("old", "AVAILABLE", 200, r.at.Add(-90*24*time.Hour))}
	_, d, s := r.look(0, "STOPPED")
	if v := d["old"]; !near(v.PerDay, 0.2833) || !v.PriceKnown || v.Cost != 0 || !v.CostComplete || v.Machine != "" || v.Boot || !v.Since.Equal(r.at) {
		t.Fatalf("a drive older than the monitor: %+v", v)
	}
	if !s.SpentComplete || s.Spent != 0 {
		t.Fatalf("%+v", s)
	}
	// Made half a day before this look, attached to a machine that is off.
	r.f.data = append(r.f.data, drive("new", "AVAILABLE", 200, r.at.Add(12*time.Hour)))
	r.f.attached = []oci.VolumeAttachment{{InstanceID: "win", VolumeID: "new", State: "ATTACHED"}, {InstanceID: "win", VolumeID: "old", State: "DETACHED"}}
	m, d, s := r.look(24*time.Hour, "STOPPED")
	if v := d["new"]; !near(v.Cost, 0.1417) || v.Machine != "win" || !v.CostComplete {
		t.Fatalf("a new drive: %+v", v)
	}
	if v := d["old"]; !near(v.Cost, 0.2833) || v.Machine != "" {
		t.Fatalf("the old one: %+v", v)
	}
	if !near(s.Spent, m.Cost+0.2833+0.1417) || !s.SpentComplete {
		t.Fatalf("in the sum: %v %v", s.Spent, s.SpentComplete)
	}
	// Moved off the machine, over a restart of the monitor: nothing is lost.
	r.f.attached = nil
	r.restart()
	if _, d, _ = r.look(24*time.Hour, "STOPPED"); d["new"].Machine != "" || !near(d["new"].Cost, 0.1417+0.2833) {
		t.Fatalf("moved: %+v", d["new"])
	}
	// Deleted: no longer shown, and its costs stay in the sum.
	r.f.data[0].State, r.f.data[1].State = "TERMINATED", "TERMINATING"
	m, d, s = r.look(time.Minute, "STOPPED")
	want := s.Spent - m.Cost
	if len(d) != 0 || !near(want, 2*0.2833+0.1417+0.2833) || !s.SpentComplete {
		t.Fatalf("deleted: %v %+v", d, s)
	}
	r.f.data = nil
	if m, _, s = r.look(24*time.Hour, "STOPPED"); !near(s.Spent-m.Cost, want) || !s.SpentComplete {
		t.Fatalf("a day after it: %+v", s)
	}
	if m, _, s = r.look(2*forget, "STOPPED"); !near(s.Spent-m.Cost, want) || !s.SpentComplete || r.usage["old"] != nil {
		t.Fatalf("forgotten: %+v", s)
	}
}

// What nobody could see makes the sum incomplete, never wrong without a word.
func TestDrivesBetweenTwoLooks(t *testing.T) {
	for name, c := range map[string]struct {
		change   func(r *rig)
		wait     time.Duration
		complete bool
	}{
		"nothing happens":                 {func(*rig) {}, time.Hour, true},
		"made and deleted":                {func(r *rig) { r.f.data = append(r.f.data, drive("x", "TERMINATED", 50, r.at.Add(time.Second))) }, time.Minute, false},
		"deleted before the monitor":      {func(r *rig) { r.f.data = append(r.f.data, drive("x", "TERMINATED", 50, r.at.Add(-time.Hour))) }, time.Minute, true},
		"deleted at some time in an hour": {func(r *rig) { r.f.data[0].State = "TERMINATED" }, time.Hour, false},
		"gone from the list":              {func(r *rig) { r.f.data = nil }, time.Minute, false},
		"no date":                         {func(r *rig) { r.f.data = append(r.f.data, drive("x", "AVAILABLE", 50, time.Time{})) }, time.Minute, false},
		"no size":                         {func(r *rig) { r.f.data[0].SizeGB = 0 }, time.Minute, false},
		"no size, then deleted":           {func(r *rig) { r.f.data[0].SizeGB, r.f.data[0].State = 0, "TERMINATED" }, time.Minute, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.f.data = []oci.Volume{drive("d", "AVAILABLE", 200, r.at.Add(-time.Hour))}
			r.look(0, "RUNNING")
			c.change(r)
			for range 2 { // and it stays so
				if _, _, s := r.look(c.wait, "RUNNING"); s.SpentComplete != c.complete {
					t.Fatalf("%+v", s)
				}
				c.wait = time.Minute
			}
		})
	}
	// A size that is known again counts for the time without one too.
	r := newRig(t)
	r.f.data = []oci.Volume{drive("d", "AVAILABLE", 0, r.at)}
	r.look(0, "RUNNING")
	if _, d, _ := r.look(24*time.Hour, "RUNNING"); d["d"].PriceKnown || d["d"].CostComplete {
		t.Fatalf("%+v", d)
	}
	r.f.data[0].SizeGB = 200
	if _, d, s := r.look(24*time.Hour, "RUNNING"); !near(d["d"].Cost, 2*0.2833) || !s.SpentComplete {
		t.Fatalf("%+v", d)
	}
}

// A boot disk is in its machine's costs, and only without it in its own.
func TestKeptBootDisk(t *testing.T) {
	r := newRig(t)
	r.f.boots = []oci.Volume{drive("b", "AVAILABLE", 256, r.at.Add(-time.Hour))}
	if _, d, s := r.look(0, "RUNNING"); len(d) != 0 || !s.SpentComplete {
		t.Fatalf("with its machine: %+v", s)
	}
	r.look(24*time.Hour, "RUNNING")
	r.f.noBoot = true
	m, d, s := r.look(time.Minute, "TERMINATED")
	if v := d["b"]; !v.Boot || v.Machine != "" || v.Cost != 0 || !near(v.PerDay, 0.36) || !near(s.Spent, m.Cost) || !s.SpentComplete {
		t.Fatalf("kept: %+v %+v", v, s)
	}
	if _, d, s = r.look(24*time.Hour, "TERMINATED"); !near(d["b"].Cost, 0.36) || !near(s.Spent, m.Cost+0.36) || !s.SpentComplete {
		t.Fatalf("a day later: %+v", s)
	}
	r.f.boots[0].State = "TERMINATED"
	if _, d, s = r.look(time.Minute, "TERMINATED"); len(d) != 0 || !s.SpentComplete {
		t.Fatalf("deleted at last: %+v", s)
	}

	// Kept already when the monitor saw it first: its time before isn't known.
	r = newRig(t)
	r.f.noBoot, r.f.boots = true, []oci.Volume{drive("b", "AVAILABLE", 256, r.at.Add(-time.Hour)), drive("made now", "AVAILABLE", 256, r.at)}
	if _, d, s := r.look(0, "TERMINATED"); len(d) != 1 || d["b"].CostComplete || s.SpentComplete {
		t.Fatalf("%+v", s)
	}

	// Its machine went while the monitor was off for long.
	r = newRig(t)
	r.f.boots = []oci.Volume{drive("b", "AVAILABLE", 256, r.at.Add(-time.Hour))}
	r.look(0, "STOPPED")
	r.f.noBoot = true
	if _, d, _ := r.look(time.Hour, "TERMINATED"); d["b"].CostComplete {
		t.Fatalf("%+v", d)
	}
}

// A machine deleted together with its disk leaves nothing open.
func TestBootDiskGoesWithItsMachine(t *testing.T) {
	r := newRig(t)
	r.f.boots = []oci.Volume{drive("b", "AVAILABLE", 256, r.at.Add(-time.Hour))}
	r.look(0, "RUNNING")
	r.look(time.Minute, "TERMINATED")
	r.f.boots = nil
	if _, _, s := r.look(time.Hour, "TERMINATED"); !s.SpentComplete {
		t.Fatalf("%+v", s)
	}
	if _, _, s := r.look(2*forget, "TERMINATED"); !s.SpentComplete || r.usage["b"] != nil {
		t.Fatalf("forgotten: %+v", s)
	}
}

func TestDrivesThatCantBeRead(t *testing.T) {
	down := errors.New("down")
	for name, change := range map[string]func(*fake){
		"drives":                  func(f *fake) { f.dataErr = down },
		"boot disks":              func(f *fake) { f.bootErr = down },
		"attachments":             func(f *fake) { f.atErr = down },
		"boot disks of machines":  func(f *fake) { f.diskErr = down },
		"the size of a boot disk": func(f *fake) { f.sizeErr = down },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			good := fake{data: []oci.Volume{drive("d", "AVAILABLE", 200, r.at)}, boots: []oci.Volume{drive("b", "AVAILABLE", 256, r.at.Add(-time.Hour))}}
			*r.f = good
			r.look(0, "RUNNING")
			change(r.f)
			for range 2 {
				if _, d, s := r.look(12*time.Hour, "RUNNING"); s.DrivesErr != "down" || len(d) != 0 || s.SpentComplete {
					t.Fatalf("%+v", s)
				}
			}
			if n := strings.Count(r.logs.String(), "the drives can't be read"); n != 1 {
				t.Errorf("logged %d times", n)
			}
			*r.f = good // the time without an answer is counted now
			if _, d, s := r.look(time.Second, "RUNNING"); s.DrivesErr != "" || len(d) != 1 || !near(d["d"].Cost, 0.2833) || !s.SpentComplete {
				t.Fatalf("afterwards: %+v", s)
			}
		})
	}
}
