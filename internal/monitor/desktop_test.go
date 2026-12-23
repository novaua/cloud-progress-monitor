package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

func TestDesktop(t *testing.T) {
	r := newRig(t)
	if m := r.step(0, "RUNNING"); m.Desktop != "" {
		t.Errorf("checked without a probe: %q", m.Desktop)
	}
	r = newRig(t)
	answers, asked := false, 0
	r.Probe = func(_ context.Context, ip string) bool {
		if asked++; ip != "10.0.0.1" {
			t.Errorf("asked %s", ip)
		}
		return answers
	}
	check := func(d time.Duration, state string, want Desktop, wantAsked int) {
		t.Helper()
		asked = 0
		if m := r.step(d, state); m.Desktop != want || asked != wantAsked {
			t.Errorf("%s after %s: %q asked %d times, want %q %d", state, d, m.Desktop, asked, want, wantAsked)
		}
	}
	check(0, "PROVISIONING", "", 0)
	check(time.Minute, "RUNNING", DesktopStarting, 1)
	check(desktopStart-time.Minute, "RUNNING", DesktopStarting, 1)
	check(time.Minute, "RUNNING", DesktopSilent, 1)
	answers = true
	check(time.Minute, "RUNNING", DesktopReady, 1)
	check(time.Minute, "STOPPED", "", 0)
	answers = false
	check(time.Minute, "RUNNING", DesktopStarting, 1) // the 20 minutes begin again

	// Not Windows as far as anybody knows, or no address: not asked.
	asked = 0
	r.f.instances = []oci.Instance{instance("odd", "VM.Standard.E5.Flex", "RUNNING")}
	r.Poll(t.Context())
	if m := r.Snapshot().Machines[0]; m.Desktop != "" || asked != 0 {
		t.Errorf("no address: %q, asked %d times", m.Desktop, asked)
	}
}
