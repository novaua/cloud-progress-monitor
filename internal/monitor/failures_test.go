package monitor

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// A detail that can't be read is said, and never makes a price look complete.
func TestMissingDetails(t *testing.T) {
	down := errors.New("down")
	for name, c := range map[string]struct {
		change  func(*fake)
		warning string
		price   bool
	}{
		"addresses": {func(f *fake) { f.netErr = down }, "Addresses: down", true},
		"address":   {func(f *fake) { f.vnicErr = down }, "Addresses: down", true},
		"disks":     {func(f *fake) { f.diskErr = down }, "Boot volumes: down", false},
		"disk size": {func(f *fake) { f.sizeErr = down }, "Boot volumes: down", false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.change(r.f)
			m := r.step(0, "RUNNING")
			if w := r.Snapshot().Warnings; len(w) != 1 || w[0] != c.warning {
				t.Errorf("warnings %q", w)
			}
			if m.PriceKnown != c.price || !c.price && m.DiskGB != 0 || c.price && m.IP != "" {
				t.Errorf("%+v", m)
			}
			*r.f = fake{} // it works again: nothing wrong was remembered
			if m = r.step(time.Minute, "RUNNING"); !m.PriceKnown || m.IP != "10.0.0.1" || len(r.Snapshot().Warnings) != 0 {
				t.Errorf("afterwards %+v", m)
			}
		})
	}
}

func TestStateFileProblems(t *testing.T) {
	r := newRig(t)
	if err := os.WriteFile(r.file, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.restart()
	r.step(0, "RUNNING") // no panic, and it counts
	if err := os.WriteFile(r.file, []byte(`{"gone":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r.restart()
	r.step(0, "RUNNING")
	if _, err := New(r.f, nil, Prices{}, filepath.Dir(r.file), nil); err == nil {
		t.Error("a state file that can't be read was taken as a missing one")
	}
	// The folder is gone: said on the page, which still works.
	r.stateFile = filepath.Join(filepath.Dir(r.file), "no", "state.json")
	if m := r.step(time.Minute, "RUNNING"); m.Running != time.Minute || !strings.Contains(strings.Join(r.Snapshot().Warnings, "\n"), "state file can't be written") {
		t.Errorf("%+v %q", m, r.Snapshot().Warnings)
	}
}

func TestRunEnds(t *testing.T) {
	r := newRig(t)
	r.f.instances = []oci.Instance{instance("win", "VM.Standard.E5.Flex", "RUNNING")}
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan struct{})
	go func() { defer close(ended); r.Run(ctx, time.Hour) }()
	for end := time.Now().Add(10 * time.Second); r.Snapshot().Updated.IsZero(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it doesn't poll at once")
		}
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it doesn't end")
	}
}

func TestProbeDesktop(t *testing.T) {
	const ip = "127.0.0.77"
	if ProbeDesktop(t.Context(), ip) {
		t.Skip("something answers there already")
	}
	ln, err := net.Listen("tcp", ip+":3389")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	if !ProbeDesktop(t.Context(), ip) {
		t.Error("the open port isn't seen")
	}
}

// A short failure doesn't make the sum incomplete for good: the time is
// charged when the price is known again.
func TestPriceMissingForAWhile(t *testing.T) {
	r := newRig(t)
	r.step(0, "RUNNING")
	r.f.diskErr = errors.New("down")
	if m := r.step(12*time.Hour, "RUNNING"); m.CostComplete || r.Snapshot().SpentComplete || m.Cost != 0 {
		t.Errorf("without a price: %+v", m)
	}
	r.restart()
	r.f.diskErr = nil
	if m := r.step(12*time.Hour, "RUNNING"); !m.CostComplete || !r.Snapshot().SpentComplete || !near(m.Cost, 6.99) {
		t.Errorf("known again: %+v", m)
	}
	// Deleted before the price came back: nobody knows.
	r.f.diskErr = errors.New("down")
	r.step(time.Minute, "RUNNING")
	if m := r.step(time.Minute, "TERMINATED"); m.CostComplete || r.Snapshot().SpentComplete {
		t.Errorf("deleted: %+v", m)
	}
}

// The monitor was off while the machine changed: it can't know the cost.
func TestChangedWhileOff(t *testing.T) {
	for _, c := range []struct {
		from, to string
		off      time.Duration
		complete bool
	}{
		{"RUNNING", "STOPPED", time.Minute, true},
		{"RUNNING", "STOPPED", 72 * time.Hour, false},
		{"STOPPED", "RUNNING", 72 * time.Hour, false},
		{"STOPPED", "TERMINATED", 72 * time.Hour, false},
		{"STOPPED", "STOPPED", 72 * time.Hour, true},
		{"TERMINATED", "TERMINATED", 72 * time.Hour, true},
	} {
		r := newRig(t)
		r.step(0, c.from)
		if m := r.step(c.off, c.to); m.CostComplete != c.complete || r.Snapshot().SpentComplete != c.complete {
			t.Errorf("%s to %s in %v: %+v", c.from, c.to, c.off, m)
		}
	}
}
