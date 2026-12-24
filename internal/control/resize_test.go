package control

import (
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

func (r *rig) prepareResize(id, ocpus, memory string) *Op {
	r.t.Helper()
	r.mon.Poll(r.t.Context())
	op, err := r.PrepareResize(r.t.Context(), Key(id), ocpus, memory)
	if err != nil {
		r.t.Fatal(err)
	}
	return op
}

func (r *rig) noResize(id, ocpus, memory, want string) {
	r.t.Helper()
	r.mon.Poll(r.t.Context())
	op, err := r.PrepareResize(r.t.Context(), Key(id), ocpus, memory)
	if err == nil || !strings.Contains(err.Error(), want) || op != nil && op.Token != "" {
		r.t.Errorf("%s OCPU, %s GB: %v, want %q", ocpus, memory, err, want)
	}
}

func TestResize(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("one", "STOPPED", 2, 16, 256)
	for _, c := range [][3]string{
		{"0", "16", "OCPUs must be"}, {"95", "95", "OCPUs must be"}, {"1.5", "16", "OCPUs must be"}, {"", "16", "OCPUs must be"},
		{"4", "x", "Memory must be"}, {"4", "3", "per OCPU"}, {"1", "65", "per OCPU"}, {"2", "16", "that size already"},
	} {
		r.noResize(id, c[0], c[1], c[2])
	}
	r.noResize("nobody", "4", "32", "isn't in the list")
	r.refused("resize", id, "unknown action") // not without a size
	r.changes()

	op := r.prepareResize(id, " 4 ", "32")
	z := op.Resize
	if !near(z.OldRunning, 6.99) || !near(z.Running, 13.61) || !near(z.Stopped, 0.36) || !near(z.AllRunning, 13.61) || !near(op.After, 0.36) {
		t.Errorf("costs %+v %+v", op, z)
	}
	for range 2 { // a double click
		if _, res := r.Run(t.Context(), op.Token); !res.OK || !strings.Contains(res.Text, "stays stopped") {
			t.Fatal(res)
		}
	}
	r.changes("RESIZE one to 4 OCPU, 32 GB")
	if e := r.Recent(1); len(e) != 1 || e[0].Action != "resize" || e[0].Result != "done" || e[0].Detail != "2 OCPU, 16 GB to 4 OCPU, 32 GB" {
		t.Errorf("log %+v", e)
	}
	// The start has the new price.
	if op := r.prepare("start", id); !near(op.After, 13.61) {
		t.Errorf("start: %+v", op)
	}
}

func TestResizeLimit(t *testing.T) { // 20 a day
	r := newRig(t)
	r.sim.Add("other", "RUNNING", 2, 16, 256) // 6.99
	id := r.sim.Add("one", "STOPPED", 2, 16, 256)
	r.noResize(id, "4", "32", "$20.60 per 24 h, over your limit")
	r.prepareResize(id, "3", "24")
	// Smaller is always possible, also over the limit.
	big := r.sim.Add("big", "STOPPED", 8, 64, 256)
	r.noResize(big, "9", "64", "over your limit")
	r.prepareResize(big, "7", "56")
	r.changes()
}

func TestResizeRefused(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("one", "STOPPED", 2, 16, 256)
	for _, s := range []string{"RUNNING", "STARTING", "STOPPING", "PROVISIONING", "TERMINATED"} {
		r.sim.SetState("one", s)
		r.noResize(id, "4", "32", "it is "+s)
	}
	r.sim.SetState("one", "STOPPED")
	run := func(op *Op, want string) {
		t.Helper()
		if _, res := r.Run(t.Context(), op.Token); res.OK || res.Unknown || !strings.Contains(res.Text, want) {
			t.Errorf("%+v, want %q", res, want)
		}
	}
	// Things that change between the question and the click.
	op := r.prepareResize(id, "4", "32")
	r.sim.SetState("one", "RUNNING")
	run(op, "it is RUNNING")
	r.sim.SetState("one", "STOPPED")
	op = r.prepareResize(id, "4", "32")
	r.sim.Rename("one", "other")
	run(op, "changed meanwhile")
	r.sim.Rename("other", "one")
	op = r.prepareResize(id, "4", "32")
	r.sim.Set(func(s *ocitest.Server) { s.ListFails = true })
	run(op, "can't be read")
	r.sim.Set(func(s *ocitest.Server) { s.ListFails = false })
	a, b := r.prepareResize(id, "3", "24"), r.prepareResize(id, "4", "32")
	if _, res := r.Run(t.Context(), a.Token); !res.OK {
		t.Fatal(res)
	}
	run(b, "changed meanwhile")
	op = r.prepareResize(id, "4", "32")
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = 400 })
	run(op, "Oracle refused it")
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = 0 })
	r.prepare("start", id) // a refused size isn't waited for
	r.changes("RESIZE one to 3 OCPU, 24 GB")
}

// Until the list has the new size, the machine would start at an unknown
// price.
func TestResizeNotListedYet(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("one", "STOPPED", 1, 8, 100)
	start := r.prepare("start", id)
	op := r.prepareResize(id, "4", "32")
	r.sim.Set(func(s *ocitest.Server) { s.HideSize = true })
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Fatal(res)
	}
	r.refused("start", id, "doesn't show the new size yet")
	r.noResize(id, "2", "16", "doesn't show the new size yet")
	if _, res := r.Run(t.Context(), start.Token); res.OK || !strings.Contains(res.Text, "new size yet") {
		t.Errorf("an older question: %+v", res)
	}
	r.sim.Set(func(s *ocitest.Server) { s.HideSize = false })
	r.prepare("start", id)
	r.changes("RESIZE one to 4 OCPU, 32 GB")

	op = r.prepareResize(id, "2", "16")
	r.sim.Set(func(s *ocitest.Server) { s.HideSize = true })
	r.Run(t.Context(), op.Token)
	r.at = r.at.Add(reserveTime + time.Second) // it never came
	r.prepare("start", id)
}

func TestResizeLostAnswer(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("one", "STOPPED", 1, 8, 100)
	op := r.prepareResize(id, "4", "32")
	r.sim.Set(func(s *ocitest.Server) { s.LoseAnswer = true })
	if _, res := r.Run(t.Context(), op.Token); !res.Unknown {
		t.Fatal(res)
	}
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Errorf("the repeat: %+v", res)
	}
	r.changes("RESIZE one to 4 OCPU, 32 GB")
}
