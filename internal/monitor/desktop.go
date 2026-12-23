package monitor

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Desktop tells whether a running Windows machine answers on the Remote
// Desktop port. Empty: not checked.
type Desktop string

const (
	DesktopReady    Desktop = "ready"
	DesktopStarting Desktop = "starting"
	DesktopSilent   Desktop = "silent" // longer than a start should take

	desktopStart = 20 * time.Minute
	probeTime    = 3 * time.Second
	maxProbes    = 8 // at the same time
)

// ProbeDesktop tries to connect to the Remote Desktop port. It sends nothing.
func ProbeDesktop(ctx context.Context, ip string) bool {
	d := net.Dialer{Timeout: probeTime}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, "3389"))
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func (m *Monitor) desktops(ctx context.Context, machines []Machine, now time.Time) {
	if m.Probe == nil {
		return
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, maxProbes)
	for n := range machines {
		mc := &machines[n]
		a, err := netip.ParseAddr(mc.IP)
		if mc.State != running || !mc.Windows() || err != nil || !a.IsPrivate() {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			switch {
			case m.Probe(ctx, mc.IP):
				mc.Desktop = DesktopReady
			case now.Sub(mc.RunningSince) < desktopStart:
				mc.Desktop = DesktopStarting
			default:
				mc.Desktop = DesktopSilent
			}
		})
	}
	wg.Wait()
}
