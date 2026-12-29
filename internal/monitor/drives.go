package monitor

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// Drive is a disk that no machine's price includes: a data drive, or a boot
// disk that was kept when its machine was deleted.
type Drive struct {
	ID, Name, State string
	Boot            bool
	SizeGB          float64
	Machine         string // the one it is attached to; empty: none, so it costs money for nothing
	PerDay          float64
	PriceKnown      bool
	Cost            float64
	CostComplete    bool
	Since           time.Time // counted from then on
}

// withMachine is the state in the state file of a boot disk whose machine has
// its costs. It is kept to know from when on a disk that stays costs by itself.
const withMachine = "WITH-MACHINE"

// closed tells whether nothing more can be missing in the costs of something
// that isn't in a list any more.
func closed(state string) bool { return ended(state) || state == withMachine }

// drives reads and counts all drives, or none: what is missed now is counted
// after the next good look. names are the machines that aren't deleted,
// booted the boot disks that they have.
func (m *Monitor) drives(ctx context.Context, now time.Time, names map[string]string, booted map[string]bool) ([]Drive, error) {
	var data, boot []oci.Volume
	machine := map[string]string{} // by drive
	for _, comp := range m.compartments {
		v, err := m.api.Volumes(ctx, comp)
		if err != nil {
			return nil, err
		}
		data = append(data, v...)
		if v, err = m.api.BootVolumes(ctx, comp); err != nil {
			return nil, err
		}
		boot = append(boot, v...)
		attached, err := m.api.VolumeAttachments(ctx, comp)
		if err != nil {
			return nil, err
		}
		for _, a := range attached {
			if name, ok := names[a.InstanceID]; ok && holds(a.State) {
				machine[a.VolumeID] = name
			}
		}
	}
	// Costs before the monitor's first look belong to the budget's usedBefore.
	began := now
	for _, u := range m.usage {
		if u.FirstSeen.Before(began) {
			began = u.FirstSeen
		}
	}
	var out []Drive
	add := func(v oci.Volume, isBoot bool) {
		perHour := m.prices.disk(v.SizeGB, v.VPUPerGB)
		known := v.SizeGB > 0
		u := m.countDrive(v, isBoot, booted[v.ID], began, now, perHour, known)
		if u == nil || closed(u.State) {
			return
		}
		out = append(out, Drive{ID: v.ID, Name: v.Name, State: v.State, Boot: isBoot, SizeGB: v.SizeGB, Machine: machine[v.ID],
			PerDay: perHour * 24, PriceKnown: known, Cost: u.Cost, CostComplete: u.complete(), Since: u.FirstSeen})
	}
	for _, v := range data {
		add(v, false)
	}
	for _, v := range boot {
		add(v, true)
	}
	slices.SortFunc(out, func(a, b Drive) int {
		return strings.Compare(a.Name+"\x00"+a.ID, b.Name+"\x00"+b.ID)
	})
	return out, nil
}

// holds tells whether a disk still belongs to the machine of an attachment.
func holds(state string) bool {
	return state == "ATTACHED" || state == "ATTACHING" || state == "DETACHING"
}

// countDrive adds the time since the last look to the drive's costs. A drive
// costs the same whether its machine runs or not. nil: not counted.
func (m *Monitor) countDrive(v oci.Volume, boot, booted bool, began, now time.Time, perHour float64, known bool) *usage {
	state := v.State
	if booted {
		state = withMachine
	}
	u := m.usage[v.ID]
	if u == nil {
		u = &usage{FirstSeen: now, LastSeen: now, State: state}
		switch {
		case booted:
		case ended(state):
			if !v.Created.After(began) {
				return nil
			}
			u.CostPartial = true // made and deleted between two looks
		case boot:
			if now.Sub(v.Created) < longGap {
				return nil // its machine is just being made, and not listed with it yet
			}
			u.CostPartial = true // nobody knows since when it is without its machine
		case v.Created.IsZero():
			u.CostPartial = true
		case v.Created.After(began) && v.Created.Before(now):
			u.FirstSeen, u.LastSeen = v.Created, v.Created
		case v.Created.Before(now):
			u.FirstSeen, u.LastSeen = began, began
		}
		m.usage[v.ID] = u
	}
	dt := max(0, now.Sub(u.LastSeen))
	switch {
	case u.State == withMachine:
		// Its machine has the costs up to now, unless nobody looked for long.
		u.CostPartial = u.CostPartial || !booted && dt > longGap
	case !ended(u.State):
		u.OpenSec += dt.Seconds()
		if known {
			u.Cost += perHour * u.OpenSec / 3600
			u.OpenSec = 0
		}
		if closed(state) && (u.OpenSec > 0 || dt > longGap) { // its price, or when it ended
			u.CostPartial, u.OpenSec = true, 0
		}
	}
	u.State, u.LastSeen = state, now
	return u
}
