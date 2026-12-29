package monitor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

type fake struct {
	instances         []oci.Instance
	listErr, imageErr error
	netErr, vnicErr   error
	diskErr, sizeErr  error

	data, boots             []oci.Volume
	attached                []oci.VolumeAttachment
	noBoot                  bool // the boot disk isn't with its machine
	dataErr, bootErr, atErr error
}

func (f *fake) Volumes(context.Context, string) ([]oci.Volume, error)     { return f.data, f.dataErr }
func (f *fake) BootVolumes(context.Context, string) ([]oci.Volume, error) { return f.boots, f.bootErr }
func (f *fake) VolumeAttachments(context.Context, string) ([]oci.VolumeAttachment, error) {
	return f.attached, f.atErr
}

func (f *fake) Instances(context.Context, string) ([]oci.Instance, error) {
	return f.instances, f.listErr
}
func (f *fake) VNICAttachments(context.Context, string) ([]oci.VNICAttachment, error) {
	if f.netErr != nil {
		return nil, f.netErr
	}
	return []oci.VNICAttachment{{InstanceID: "win", VNICID: "v1", State: "ATTACHED"}, {InstanceID: "win", VNICID: "v2", State: "ATTACHED"},
		{InstanceID: "win", VNICID: "v3", State: "DETACHED"}}, nil
}
func (f *fake) VNIC(_ context.Context, id string) (oci.VNIC, error) {
	return oci.VNIC{PrivateIP: "10.0.0." + id[1:], Primary: id == "v1"}, f.vnicErr
}
func (f *fake) Image(context.Context, string) (oci.Image, error) {
	return oci.Image{OS: "Windows", OSVersion: "Server 2025 Standard"}, f.imageErr
}
func (f *fake) BootVolumeAttachments(context.Context, string, string) ([]oci.BootVolumeAttachment, error) {
	if f.diskErr != nil {
		return nil, f.diskErr
	}
	if f.noBoot {
		return []oci.BootVolumeAttachment{{InstanceID: "win", BootVolumeID: "b", State: "DETACHED"}}, nil
	}
	return []oci.BootVolumeAttachment{{InstanceID: "win", BootVolumeID: "b", State: "ATTACHED"},
		{InstanceID: "odd", BootVolumeID: "b", State: "ATTACHED"}}, nil
}
func (f *fake) BootVolume(context.Context, string) (oci.BootVolume, error) {
	return oci.BootVolume{SizeGB: 256, VPUPerGB: 10}, f.sizeErr
}

func instance(id, shape, state string) oci.Instance {
	i := oci.Instance{ID: id, Name: id, State: state, Shape: shape}
	i.ShapeConfig.OCPUs, i.ShapeConfig.MemoryGB, i.Source.ImageID = 2, 16, "img"
	return i
}

type rig struct {
	*Monitor
	t    *testing.T
	f    *fake
	at   time.Time
	logs bytes.Buffer
	file string
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, f: &fake{}, at: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC), file: filepath.Join(t.TempDir(), "state.json")}
	r.restart()
	return r
}

func (r *rig) restart() {
	m, err := New(r.f, []string{"c"}, DefaultPrices(), r.file, slog.New(slog.NewTextHandler(&r.logs, nil)))
	if err != nil {
		r.t.Fatal(err)
	}
	m.now = func() time.Time { return r.at }
	r.Monitor = m
}

func (r *rig) step(d time.Duration, state string) Machine {
	r.t.Helper()
	r.at = r.at.Add(d)
	r.f.instances = []oci.Instance{instance("win", "VM.Standard.E5.Flex", state)}
	r.Poll(r.t.Context())
	s := r.Snapshot()
	if s.Err != "" || len(s.Machines) != 1 || !s.Updated.Equal(r.at) {
		r.t.Fatalf("%+v", s)
	}
	return s.Machines[0]
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.006 }

// The numbers are those of the plan: 6.99 a day running, 0.36 stopped.
func TestUsageAndCost(t *testing.T) {
	r := newRig(t)
	m := r.step(0, "RUNNING")
	if m.IP != "10.0.0.1" || m.OS != "Windows Server 2025 Standard" || m.DiskGB != 256 || !near(m.PerDay, 6.99) || !m.PriceKnown || m.SinceExact || m.Cost != 0 {
		t.Fatalf("%+v", m)
	}
	m = r.step(24*time.Hour, "RUNNING")
	if m.Running != 24*time.Hour || !near(m.Cost, 6.99) || !m.CostComplete {
		t.Fatalf("a day: %+v", m)
	}
	r.step(0, "STOPPED")
	r.restart() // the usage survives
	m = r.step(24*time.Hour, "STOPPED")
	if m.Running != 24*time.Hour || !near(m.Cost, 6.99+0.36) || !near(m.PerDay, 0.36) || !m.RunningSince.IsZero() {
		t.Fatalf("stopped: %+v", m)
	}
	start := r.at.Add(time.Hour)
	if m = r.step(time.Hour, "RUNNING"); !m.RunningSince.Equal(start) || !m.SinceExact || m.Running != 24*time.Hour {
		t.Fatalf("started again: %+v", m)
	}
	r.step(0, "TERMINATED")
	cost := r.Snapshot().Machines[0].Cost
	if m = r.step(24*time.Hour, "TERMINATED"); m.Cost != cost || m.PerDay != 0 {
		t.Fatalf("terminated: %+v", m)
	}
	if m = r.step(-time.Hour, "TERMINATED"); m.Cost != cost {
		t.Fatalf("clock went back: %+v", m)
	}
}

func TestUnknownPrices(t *testing.T) {
	r := newRig(t)
	r.f.instances = []oci.Instance{instance("odd", "BM.Strange", "RUNNING")}
	r.Poll(t.Context())
	r.at = r.at.Add(time.Hour)
	r.Poll(t.Context())
	if m := r.Snapshot().Machines[0]; m.PriceKnown || m.CostComplete {
		t.Fatalf("unknown shape: %+v", m)
	}
	// Without its image nobody knows whether the license is due.
	r = newRig(t)
	r.f.imageErr = errors.New("no")
	if m := r.step(0, "RUNNING"); m.PriceKnown || len(r.Snapshot().Warnings) != 1 {
		t.Fatalf("no image: %+v", m)
	}
}

func TestFailedPollKeepsOldData(t *testing.T) {
	r := newRig(t)
	r.step(0, "RUNNING")
	good := r.at
	r.f.listErr = errors.New("down")
	for range 3 {
		r.at = r.at.Add(time.Minute)
		r.Poll(t.Context())
	}
	s := r.Snapshot()
	if s.Err != "down" || len(s.Machines) != 1 || !s.Updated.Equal(good) {
		t.Fatalf("%+v", s)
	}
	if n := strings.Count(r.logs.String(), "poll failed"); n != 1 {
		t.Errorf("logged %d times", n)
	}
	r.f.listErr = nil
	if m := r.step(time.Minute, "RUNNING"); m.Running != 4*time.Minute {
		t.Errorf("the gap: %v", m.Running)
	}
}

func TestStateFile(t *testing.T) {
	r := newRig(t)
	r.step(0, "RUNNING")
	if fi, err := os.Stat(r.file); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("%v %v", fi, err)
	}
	r.f.instances = nil // gone from the list, forgotten later
	r.at = r.at.Add(forget + time.Hour)
	r.Poll(t.Context())
	if r.usage["win"] != nil {
		t.Errorf("not forgotten: %v", r.usage)
	}
	os.WriteFile(r.file, []byte("{broken"), 0o600)
	if _, err := New(r.f, nil, Prices{}, r.file, slog.Default()); err == nil {
		t.Error("a broken state file was accepted")
	}
}
