package control

import (
	"errors"
	"strings"
	"testing"

	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

func (r *rig) prepareDelete(id, name, disk string) *Op {
	r.t.Helper()
	r.mon.Poll(r.t.Context())
	op, err := r.PrepareDelete(r.t.Context(), Key(id), name, disk)
	if err != nil {
		r.t.Fatal(err)
	}
	return op
}

func TestDelete(t *testing.T) {
	r := newRig(t)
	a, b := r.sim.Add("one", "RUNNING", 2, 16, 256), r.sim.Add("two", "STOPPED", 2, 16, 256)
	r.mon.Poll(t.Context())
	for _, c := range []struct{ key, name, disk, want string }{
		{Key(a), "", DeleteDisk, "isn't the machine's name"},
		{Key(a), "two", DeleteDisk, "isn't the machine's name"},
		{Key(a), "ONE", DeleteDisk, "isn't the machine's name"},
		{Key(a), "one", "", "Choose what happens to the disk"},
		{Key(a), "one", "maybe", "Choose what happens to the disk"},
		{"made up", "one", DeleteDisk, "isn't in the list"},
	} {
		op, err := r.PrepareDelete(t.Context(), c.key, c.name, c.disk)
		if err == nil || !strings.Contains(err.Error(), c.want) || op != nil && op.Token != "" {
			t.Errorf("%+v: %v", c, err)
		}
	}
	// Not without the name, by way of start and stop.
	r.refused("delete", a, "unknown action")
	r.changes()

	op := r.prepareDelete(a, "one", DeleteDisk)
	if !near(op.Before, 6.99+0.36) || !near(op.After, 0.36) || !near(op.Delete.DiskPerDay, 0.36) {
		t.Errorf("costs %+v %+v", op, op.Delete)
	}
	for range 2 { // a double click
		if _, res := r.Run(t.Context(), op.Token); !res.OK || !strings.Contains(res.Text, "and its disk") {
			t.Fatal(res)
		}
	}
	r.changes("DELETE one with its disk")
	if sum, err := r.committed(""); err != nil || !near(sum, 0.36) {
		t.Errorf("still counted: %v %v", sum, err)
	}
	if e := r.Recent(1); len(e) != 1 || e[0].Action != "delete" || e[0].Result != "done" || e[0].Detail != "with its disk" {
		t.Errorf("log %+v", e)
	}
	op = r.prepareDelete(b, "two", KeepDisk)
	if _, res := r.Run(t.Context(), op.Token); !res.OK || !strings.Contains(res.Text, "disk is kept") {
		t.Fatal(res)
	}
	r.changes("DELETE one with its disk", "DELETE two, disk kept")
}

func TestDeleteRefused(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("bridge", "RUNNING", 1, 1, 50)
	try := func(want string) {
		t.Helper()
		r.mon.Poll(t.Context())
		if _, err := r.PrepareDelete(t.Context(), Key(id), "bridge", DeleteDisk); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
	}
	r.self = id
	try("cut you off")
	r.self, r.err = "", errors.New("no answer")
	try("isn't known which machine")
	r.err = nil
	for _, s := range []string{"PROVISIONING", "STOPPING", "TERMINATING", "TERMINATED"} {
		r.sim.SetState("bridge", s)
		try("it is " + s)
	}
	r.sim.SetState("bridge", "RUNNING")

	// Things that change between the question and the click.
	run := func(op *Op, want string) {
		t.Helper()
		if _, res := r.Run(t.Context(), op.Token); res.OK || res.Unknown || !strings.Contains(res.Text, want) {
			t.Errorf("%+v, want %q", res, want)
		}
	}
	op := r.prepareDelete(id, "bridge", DeleteDisk)
	r.self = id
	run(op, "cut you off")
	r.self = ""
	op = r.prepareDelete(id, "bridge", DeleteDisk)
	r.sim.Rename("bridge", "other")
	run(op, "name has changed")
	r.sim.Rename("other", "bridge")
	op = r.prepareDelete(id, "bridge", DeleteDisk)
	r.sim.Set(func(s *ocitest.Server) { s.ListFails = true })
	run(op, "can't be read")
	r.sim.Set(func(s *ocitest.Server) { s.ListFails = false })
	op = r.prepareDelete(id, "bridge", DeleteDisk)
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = 409 })
	run(op, "Oracle refused it")
	r.changes()
}

func TestDeleteLostAnswer(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("one", "RUNNING", 2, 16, 256)
	op := r.prepareDelete(id, "one", DeleteDisk)
	r.sim.Set(func(s *ocitest.Server) { s.LoseAnswer = true })
	if _, res := r.Run(t.Context(), op.Token); !res.Unknown {
		t.Fatal(res)
	}
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Errorf("the repeat finds it gone: %+v", res)
	}
	r.changes("DELETE one with its disk")
}
