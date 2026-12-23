package control

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

type rig struct {
	*Control
	t    *testing.T
	sim  *ocitest.Server
	at   time.Time
	self string
	err  error
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, sim: ocitest.New(t), at: time.Now()}
	log := slog.New(slog.DiscardHandler)
	m, err := monitor.New(r.sim.Client, []string{"root"}, monitor.DefaultPrices(), filepath.Join(t.TempDir(), "state.json"), log)
	if err != nil {
		t.Fatal(err)
	}
	r.Control = New(r.sim.Client, m, "root", 20, func(context.Context) (string, error) { return r.self, r.err }, filepath.Join(t.TempDir(), "actions.jsonl"), log)
	r.now = func() time.Time { return r.at }
	return r
}

func (r *rig) prepare(kind, id string) *Op {
	r.t.Helper()
	r.mon.Poll(r.t.Context())
	op, err := r.Prepare(r.t.Context(), kind, Key(id))
	if err != nil {
		r.t.Fatal(err)
	}
	return op
}

func (r *rig) refused(kind, id, want string) {
	r.t.Helper()
	r.mon.Poll(r.t.Context())
	if _, err := r.Prepare(r.t.Context(), kind, Key(id)); err == nil || !strings.Contains(err.Error(), want) {
		r.t.Errorf("%s: %v, want %q", kind, err, want)
	}
}

func (r *rig) changes(want ...string) {
	r.t.Helper()
	if got := r.sim.Changes(); !slices.Equal(got, want) {
		r.t.Errorf("changes %q, want %q", got, want)
	}
}

func form(preset int, change func(*Form)) Form {
	f := Presets[preset].Form
	f.Subnet, f.Domain = Key("sub-priv"), "AD-1"
	if change != nil {
		change(&f)
	}
	return f
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.006 }

func TestStartAndStop(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("dev-pc", "STOPPED", 2, 16, 256)
	r.refused("stop", id, "it is STOPPED")
	r.refused("explode", id, "unknown action")
	r.refused("start", "nobody", "isn't in the list")
	op := r.prepare("start", id)
	if !near(op.Before, 0.36) || !near(op.After, 6.99) {
		t.Errorf("costs %v %v", op.Before, op.After)
	}
	r.changes()   // nothing before the confirmation
	for range 3 { // a double click
		if _, res := r.Run(t.Context(), op.Token); !res.OK {
			t.Fatal(res)
		}
	}
	r.changes("START dev-pc")
	r.refused("start", id, "it is STARTING")
	r.sim.SetState("dev-pc", "RUNNING")
	op = r.prepare("stop", id)
	if !near(op.After, 0.36) {
		t.Errorf("after the stop: %v", op.After)
	}
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Fatal(res)
	}
	r.changes("START dev-pc", "SOFTSTOP dev-pc")
	if sum, err := r.committed(""); err != nil || !near(sum, 0.36) {
		t.Errorf("still counted as running: %v %v", sum, err)
	}
	log := r.Recent(3)
	if len(log) != 3 || log[0].Result != "done" || log[0].Action != "stop" || log[1].Result != "sending" || log[2].Action != "start" {
		t.Errorf("log %+v", log)
	}
}

func TestOwnMachine(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("bridge", "RUNNING", 1, 1, 50)
	r.self = id
	r.refused("stop", id, "cut you off")
	r.self, r.err = "", errors.New("no answer")
	r.refused("stop", id, "isn't known which machine")
	r.changes()
}

func TestChangedMeanwhile(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("dev-pc", "STOPPED", 2, 16, 256)
	op := r.prepare("start", id)
	r.sim.SetState("dev-pc", "TERMINATED")
	if _, res := r.Run(t.Context(), op.Token); res.OK || !strings.Contains(res.Text, "it is TERMINATED") {
		t.Error(res)
	}
	r.sim.SetState("dev-pc", "STOPPED")
	op = r.prepare("start", id)
	r.at = r.at.Add(opTime + time.Second)
	if _, res := r.Run(t.Context(), op.Token); res.OK || !strings.Contains(res.Text, "too old") {
		t.Error(res)
	}
	if _, res := r.Run(t.Context(), "made up"); res.OK || !strings.Contains(res.Text, "too old") {
		t.Error(res)
	}
	r.changes()
}

func TestCostLimit(t *testing.T) {
	r := newRig(t)
	a := r.sim.Add("one", "STOPPED", 4, 32, 256) // 13.61 running
	b := r.sim.Add("two", "STOPPED", 2, 16, 256) // 6.99
	first, second := r.prepare("start", a), r.prepare("start", b)
	if _, res := r.Run(t.Context(), first.Token); !res.OK {
		t.Fatal(res)
	}
	// Both were allowed when asked; together they are over $20.
	if _, res := r.Run(t.Context(), second.Token); res.OK || !strings.Contains(res.Text, "over your limit of $20.00") {
		t.Errorf("%+v", res)
	}
	r.refused("start", b, "over your limit")
	if _, bad := r.PrepareCreate(t.Context(), form(0, nil)); len(bad) != 1 || !strings.Contains(bad[0], "over your limit") {
		t.Error(bad)
	}
	r.sim.Set(func(s *ocitest.Server) { s.ListFails = true })
	r.refused("start", b, "can't be read now")
	r.changes("START one")
}

func TestCreate(t *testing.T) {
	r := newRig(t)
	r.mon.Poll(t.Context())
	op, bad := r.PrepareCreate(t.Context(), form(0, nil))
	if bad != nil {
		t.Fatal(bad)
	}
	e := op.Create
	if !near(e.Running, 6.99) || !near(e.Stopped, 0.36) || !near(e.EightHours, 2.57) || !near(e.PerMonth, 209.6) || e.Image != "Windows-Server-2025-Standard-Edition-VM-2026.11.14-3" {
		t.Errorf("%+v", e)
	}
	r.changes()
	r.sim.Set(func(s *ocitest.Server) { s.Hide = true })
	for range 2 {
		if _, res := r.Run(t.Context(), op.Token); !res.OK {
			t.Fatal(res)
		}
	}
	r.changes("CREATE dev-pc")
	l := r.sim.Launched()[0]
	if l.Compartment != "root" || l.AvailabilityDomain != "AD-1" || l.Shape != "VM.Standard.E5.Flex" || l.ShapeConfig.OCPUs != 2 || l.ShapeConfig.MemoryGB != 16 ||
		l.Source.Type != "image" || l.Source.ImageID != "newest" || l.Source.DiskGB != 256 || l.Source.VPUPerGB != 10 || l.VNIC.SubnetID != "sub-priv" || l.VNIC.PublicIP {
		t.Errorf("%+v", l)
	}
	// It counts before the list shows it, and while its disk isn't known.
	for _, hide := range []bool{true, false} {
		r.sim.Set(func(s *ocitest.Server) { s.Hide = hide })
		r.mon.Poll(t.Context())
		if sum, err := r.committed(""); err != nil || !near(sum, 6.99) {
			t.Errorf("hidden %v: %v %v", hide, sum, err)
		}
	}
	r.sim.SetState("dev-pc", "RUNNING")
	r.mon.Poll(t.Context())
	if _, bad := r.PrepareCreate(t.Context(), form(0, func(f *Form) { f.Name = "DEV-PC" })); len(bad) != 1 || !strings.Contains(bad[0], "already") {
		t.Error(bad)
	}
	if op, bad := r.PrepareCreate(t.Context(), form(1, nil)); bad != nil || !near(op.Create.Running, 3.24) || !near(op.After, 10.23) {
		t.Errorf("agent: %+v %v", op, bad)
	}
}

func TestCreateForm(t *testing.T) {
	r := newRig(t)
	r.mon.Poll(t.Context())
	for want, change := range map[string]func(*Form){
		"The name":            func(f *Form) { f.Name = "sixteen-letters-" },
		"name needs":          func(f *Form) { f.Name = "<b>" },
		"a system":            func(f *Form) { f.System = "DOS" },
		"processor type":      func(f *Form) { f.Shape = "BM.Huge" },
		"OCPUs must":          func(f *Form) { f.OCPUs = "1.5" },
		"Memory must":         func(f *Form) { f.MemoryGB = "" },
		"per OCPU":            func(f *Form) { f.MemoryGB = "999" },
		"Disk must":           func(f *Form) { f.DiskGB = "49" },
		"a network":           func(f *Form) { f.Subnet = Key("sub-old") },
		"availability domain": func(f *Form) { f.Domain = "AD-9" },
		"public addresses":    func(f *Form) { f.PublicIP = true },
	} {
		if _, bad := r.PrepareCreate(t.Context(), form(0, change)); len(bad) != 1 || !strings.Contains(bad[0], want) {
			t.Errorf("%s: %q", want, bad)
		}
	}
	if _, bad := r.PrepareCreate(t.Context(), form(0, func(f *Form) { f.PublicIP, f.Subnet = true, Key("sub-pub") })); bad != nil {
		t.Error(bad)
	}
}

func TestLostAnswer(t *testing.T) {
	r := newRig(t)
	r.mon.Poll(t.Context())
	op, bad := r.PrepareCreate(t.Context(), form(0, nil))
	if bad != nil {
		t.Fatal(bad)
	}
	r.sim.Set(func(s *ocitest.Server) { s.LoseAnswer = true })
	if _, res := r.Run(t.Context(), op.Token); !res.Unknown || !strings.Contains(res.Text, "Trying again is safe") {
		t.Fatalf("%+v", res)
	}
	r.at = r.at.Add(opTime + time.Second) // a repeat doesn't get too old so soon
	if _, res := r.Run(t.Context(), op.Token); !res.OK {
		t.Fatalf("%+v", res)
	}
	r.changes("CREATE dev-pc") // once
}

func TestRefusedByOracle(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("dev-pc", "STOPPED", 2, 16, 256)
	op := r.prepare("start", id)
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = 400 })
	if _, res := r.Run(t.Context(), op.Token); res.OK || res.Unknown || !strings.Contains(res.Text, "LimitExceeded: no room") {
		t.Errorf("%+v", res)
	}
	if sum, err := r.committed(""); err != nil || !near(sum, 0.36) {
		t.Errorf("still reserved: %v %v", sum, err)
	}
	op = r.prepare("start", id)
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = 503 })
	if _, res := r.Run(t.Context(), op.Token); !res.Unknown {
		t.Errorf("%+v", res)
	}
	r.changes()
}

func TestSelf(t *testing.T) {
	answer, calls := "nonsense", 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		calls++
		if q.Header.Get("Authorization") != "Bearer Oracle" {
			t.Error("no header")
		}
		fmt.Fprint(w, answer)
	}))
	defer s.Close()
	self := selfAt("auto", s.URL)
	if _, err := self(t.Context()); err == nil {
		t.Error("nonsense accepted")
	}
	answer = "ocid1.instance.test"
	for range 2 {
		if id, err := self(t.Context()); err != nil || id != answer {
			t.Error(id, err)
		}
	}
	if calls != 2 {
		t.Errorf("asked %d times", calls)
	}
	if id, err := selfAt("none", "")(t.Context()); id != "" || err != nil {
		t.Error(id, err)
	}
}
