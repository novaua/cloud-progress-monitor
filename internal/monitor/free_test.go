package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

func TestFreeMachines(t *testing.T) {
	r := newRig(t)
	poll := func(d time.Duration, shape, state string) (Machine, Snapshot) {
		t.Helper()
		r.f.instances = []oci.Instance{instance("win", shape, state)}
		r.at = r.at.Add(d)
		r.Poll(t.Context())
		s := r.Snapshot()
		return s.Machines[0], s
	}
	r.prices.WindowsOCPU = 0 // the fake has only Windows, and its license isn't free
	const micro = "VM.Standard.E2.1.Micro"
	poll(0, micro, "RUNNING")
	if m, s := poll(24*time.Hour, micro, "RUNNING"); m.Free || !near(m.Cost, 0.36) || !near(s.Spent, 0.36) {
		t.Fatalf("not named: its disk costs money: %+v", m)
	}
	r.Free = []string{"win"}
	for _, state := range []string{"RUNNING", "STOPPED"} {
		if m, s := poll(24*time.Hour, micro, state); !m.Free || !m.PriceKnown || m.PerDay+m.RunPerDay+m.StopPerDay+m.Cost+s.Spent != 0 || !s.SpentComplete || len(s.Warnings) != 0 {
			t.Fatalf("free, also before: %+v %+v", m, s)
		}
	}
	if m, s := poll(24*time.Hour, micro, "TERMINATED"); m.Cost+s.Spent != 0 {
		t.Fatalf("deleted: %+v", s)
	}

	// A name doesn't make a big machine free.
	r = newRig(t)
	r.Free = []string{"win"}
	poll(0, "VM.Standard.E5.Flex", "RUNNING")
	m, s := poll(24*time.Hour, "VM.Standard.E5.Flex", "RUNNING")
	if m.Free || !near(m.Cost, 6.99) || !near(s.Spent, 6.99) || len(s.Warnings) != 1 || !strings.Contains(s.Warnings[0], "isn't free") {
		t.Fatalf("%+v", s)
	}
}
