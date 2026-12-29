// Package monitor polls the Oracle API and keeps what the page shows.
package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// API is what the monitor needs of oci.Client.
type API interface {
	Instances(ctx context.Context, compartment string) ([]oci.Instance, error)
	VNICAttachments(ctx context.Context, compartment string) ([]oci.VNICAttachment, error)
	VNIC(ctx context.Context, id string) (oci.VNIC, error)
	Image(ctx context.Context, id string) (oci.Image, error)
	BootVolumeAttachments(ctx context.Context, compartment, ad string) ([]oci.BootVolumeAttachment, error)
	BootVolume(ctx context.Context, id string) (oci.BootVolume, error)
	BootVolumes(ctx context.Context, compartment string) ([]oci.Volume, error)
	Volumes(ctx context.Context, compartment string) ([]oci.Volume, error)
	VolumeAttachments(ctx context.Context, compartment string) ([]oci.VolumeAttachment, error)
}

// Machine is one instance as the page shows it.
type Machine struct {
	ID                         string
	Name, State, Shape, IP, OS string
	OCPUs, MemoryGB, DiskGB    float64
	RunningSince               time.Time // zero unless running
	SinceExact                 bool      // false: it ran already when first seen
	Running                    time.Duration
	PerDay                     float64 // USD per 24 h in the present state
	RunPerDay, StopPerDay      float64 // USD per 24 h when running and when stopped
	PriceKnown                 bool
	Free                       bool    // in the account's free tier, with its boot disk
	Cost                       float64 // USD since first seen
	CostComplete               bool    // false: some of the time had no known price
	FirstSeen                  time.Time
	Desktop                    Desktop
}

// Windows tells whether the machine is known to run Windows.
func (m Machine) Windows() bool { return strings.HasPrefix(m.OS, "Windows") }

// Snapshot is the result of the last good poll, and the error of a later one.
type Snapshot struct {
	Machines []Machine
	Updated  time.Time // zero before the first good poll
	Err      string
	Warnings []string // details that could not be read

	Drives    []Drive // those that no machine's price includes
	DrivesErr string  // why they can't be read now; Drives is empty then

	Spent         float64 // USD, all machines and drives ever seen, also deleted ones
	SpentComplete bool    // false: it may be more
}

type usage struct {
	FirstSeen    time.Time `json:"firstSeen"`
	LastSeen     time.Time `json:"lastSeen"`
	State        string    `json:"state"`
	RunningSince time.Time `json:"runningSince,omitzero"`
	SinceExact   bool      `json:"sinceExact"`
	RunningSec   float64   `json:"runningSeconds"`
	Cost         float64   `json:"costUSD"`
	CostPartial  bool      `json:"costPartial,omitempty"`

	// Time that had no known price, charged as soon as there is one.
	OpenSec    float64 `json:"openSeconds,omitempty"`
	OpenRunSec float64 `json:"openRunningSeconds,omitempty"`
}

const (
	running    = "RUNNING"
	terminated = "TERMINATED"
	longGap    = 10 * time.Minute
	forget     = 30 * 24 * time.Hour // an instance that is gone, but not its costs
)

func (u *usage) complete() bool { return !u.CostPartial && u.OpenSec == 0 }

type Monitor struct {
	api          API
	compartments []string
	prices       Prices
	stateFile    string
	log          *slog.Logger
	now          func() time.Time

	// Probe tells whether Windows at this address answers on the Remote
	// Desktop port; nil: not checked. Set it before the first poll.
	Probe func(ctx context.Context, ip string) bool

	// Free are the names of machines in the account's free tier: neither they
	// nor their boot disks cost anything. Set it before the first poll.
	Free []string

	polling sync.Mutex // held by Poll; guards the next three
	usage   map[string]*usage
	vnics   map[string]oci.VNIC
	images  map[string]oci.Image

	mu   sync.Mutex
	snap Snapshot
}

// New loads the state file; a missing one starts from nothing.
func New(api API, compartments []string, prices Prices, stateFile string, log *slog.Logger) (*Monitor, error) {
	m := &Monitor{api: api, compartments: compartments, prices: prices, stateFile: stateFile, log: log, now: time.Now,
		usage: map[string]*usage{}, vnics: map[string]oci.VNIC{}, images: map[string]oci.Image{}}
	data, err := os.ReadFile(stateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &m.usage); err != nil {
		return nil, fmt.Errorf("%s: %w", stateFile, err)
	}
	for id, u := range m.usage {
		if u == nil {
			delete(m.usage, id)
		}
	}
	if m.usage == nil { // the file says null
		m.usage = map[string]*usage{}
	}
	return m, nil
}

// SetClock is for tests of other packages. Call it before the first poll.
func (m *Monitor) SetClock(now func() time.Time) { m.now = now }

// Prices are the prices in use.
func (m *Monitor) Prices() Prices { return m.prices }

func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap
}

// Run polls until ctx ends.
func (m *Monitor) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		m.Poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Poll reads everything once. When a list can't be read, the last good
// snapshot stays, with the error.
func (m *Monitor) Poll(ctx context.Context) {
	m.polling.Lock()
	defer m.polling.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	now := m.now()
	machines, drives, warnings, err := m.read(ctx, now)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		m.mu.Lock()
		first := m.snap.Err != err.Error()
		m.snap.Err = err.Error()
		m.mu.Unlock()
		if first {
			m.log.Error("poll failed", "err", err)
		}
		return
	}
	m.desktops(ctx, machines, m.now())
	if err := m.save(); err != nil {
		warnings = append(warnings, "The state file can't be written: "+err.Error())
	}
	next := Snapshot{Machines: machines, Updated: m.now(), Warnings: warnings, Drives: drives.list, DrivesErr: drives.err}
	next.Spent, next.SpentComplete = m.spent(now)
	next.SpentComplete = next.SpentComplete && drives.err == ""
	m.mu.Lock()
	old := m.snap
	m.snap = next
	m.mu.Unlock()
	if old.Err != "" {
		m.log.Info("poll works again")
	}
	if len(warnings) > 0 && !slices.Equal(old.Warnings, warnings) {
		m.log.Warn("details missing", "warnings", warnings)
	}
	if next.DrivesErr != "" && old.DrivesErr != next.DrivesErr {
		m.log.Warn("the drives can't be read", "err", next.DrivesErr)
	}
}

type drivesRead struct {
	list []Drive
	err  string
}

func (m *Monitor) read(ctx context.Context, now time.Time) (out []Machine, drives drivesRead, warnings []string, err error) {
	names, booted := map[string]string{}, map[string]bool{}
	var bootErr error
	warn := func(what string, err error) { warnings = append(warnings, what+": "+err.Error()) }
	for _, comp := range m.compartments {
		instances, err := m.api.Instances(ctx, comp)
		if err != nil {
			return nil, drives, nil, err
		}
		ips := map[string]string{}
		if len(instances) > 0 {
			if ips, err = m.addresses(ctx, comp); err != nil {
				warn("Addresses", err)
			}
		}
		disks := map[string]oci.BootVolume{}
		var ads []string
		for _, i := range instances {
			if !slices.Contains(ads, i.AvailabilityDomain) {
				ads = append(ads, i.AvailabilityDomain)
				if err := m.disks(ctx, comp, i.AvailabilityDomain, disks, booted); err != nil {
					bootErr = err
					warn("Boot volumes", err)
				}
			}
		}
		for _, i := range instances {
			if !ended(i.State) {
				names[i.ID] = i.Name
			}
			mc := Machine{ID: i.ID, Name: i.Name, State: i.State, Shape: i.Shape, IP: ips[i.ID],
				OCPUs: i.ShapeConfig.OCPUs, MemoryGB: i.ShapeConfig.MemoryGB}
			img, err := m.image(ctx, i.Source.ImageID)
			if err != nil {
				warn("Image of "+i.Name, err)
			}
			mc.OS = strings.TrimSpace(img.OS + " " + img.OSVersion)
			disk, hasDisk := disks[i.ID]
			mc.DiskGB = disk.SizeGB
			compute, diskCost, known := m.prices.hourly(i, img.OS, disk)
			// Without the OS or the disk, the price would be too low.
			known = known && img.OS != "" && (hasDisk || i.State == terminated)
			named := slices.Contains(m.Free, i.Name)
			if mc.Free = named && known && compute == 0; mc.Free {
				diskCost = 0
			} else if named && known && i.State != terminated {
				warnings = append(warnings, i.Name+" is in freeMachines, but its size isn't free: its costs are counted.")
			}
			m.count(i, now, compute, diskCost, known, &mc)
			if mc.Free { // nor did it cost anything before
				u := m.usage[i.ID]
				u.Cost, u.CostPartial, u.OpenSec, u.OpenRunSec = 0, false, 0, 0
				mc.Cost, mc.CostComplete = 0, true
			}
			out = append(out, mc)
		}
	}
	// Without the machines' boot disks, those would look like forgotten ones.
	if bootErr == nil {
		drives.list, bootErr = m.drives(ctx, now, names, booted)
	}
	if bootErr != nil {
		drives.err = bootErr.Error()
	}
	m.forgetOld(now)
	slices.SortFunc(out, func(a, b Machine) int {
		if d := order(a.State) - order(b.State); d != 0 {
			return d
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, drives, warnings, nil
}

func order(state string) int {
	switch state {
	case terminated:
		return 2
	case "STOPPED":
		return 1
	}
	return 0
}

// count adds the time since the last poll to the instance's usage. Time in
// which the monitor itself was off counts as running only when the instance
// ran before and after it.
func (m *Monitor) count(i oci.Instance, now time.Time, compute, disk float64, known bool, mc *Machine) {
	u := m.usage[i.ID]
	if u == nil {
		u = &usage{FirstSeen: now, LastSeen: now}
		m.usage[i.ID] = u
		if i.State == running {
			u.RunningSince = now
		}
	} else {
		dt := max(0, now.Sub(u.LastSeen))
		ran := u.State == running && i.State == running
		if ran {
			u.RunningSec += dt.Seconds()
		}
		if u.State != terminated && dt > 0 {
			u.OpenSec += dt.Seconds()
			if ran {
				u.OpenRunSec += dt.Seconds()
			}
			switch {
			case i.State == terminated && u.OpenSec > dt.Seconds():
				u.CostPartial = true // its price can't be found out any more
				u.OpenSec, u.OpenRunSec = 0, 0
			case known:
				u.Cost += (disk*u.OpenSec + compute*u.OpenRunSec) / 3600
				u.OpenSec, u.OpenRunSec = 0, 0
			}
			// Nobody saw when it changed.
			if dt > longGap && i.State != u.State && (u.State == running || i.State == running || i.State == terminated) {
				u.CostPartial = true
			}
		}
		switch {
		case i.State != running:
			u.RunningSince, u.SinceExact = time.Time{}, false
		case u.State != running:
			u.RunningSince, u.SinceExact = now, true
		}
	}
	u.State, u.LastSeen = i.State, now

	mc.FirstSeen = u.FirstSeen
	mc.RunningSince, mc.SinceExact = u.RunningSince, u.SinceExact
	mc.Running = time.Duration(u.RunningSec * float64(time.Second))
	mc.Cost, mc.CostComplete, mc.PriceKnown = u.Cost, u.complete(), known
	mc.RunPerDay, mc.StopPerDay = (compute+disk)*24, disk*24
	if i.State != terminated {
		mc.PerDay = disk * 24
	}
	if i.State == running {
		mc.PerDay += compute * 24
	}
}

// addresses maps instances to their private IP. It returns what it has with
// the first error.
func (m *Monitor) addresses(ctx context.Context, comp string) (map[string]string, error) {
	ips := map[string]string{}
	list, err := m.api.VNICAttachments(ctx, comp)
	if err != nil {
		return ips, err
	}
	var first error
	for _, a := range list {
		if a.State != "ATTACHED" || a.VNICID == "" {
			continue
		}
		v, ok := m.vnics[a.VNICID]
		if !ok {
			if v, err = m.api.VNIC(ctx, a.VNICID); err != nil {
				if first == nil {
					first = err
				}
				continue
			}
			m.vnics[a.VNICID] = v
		}
		if v.Primary {
			ips[a.InstanceID] = v.PrivateIP
		}
	}
	return ips, first
}

func (m *Monitor) image(ctx context.Context, id string) (oci.Image, error) {
	if id == "" {
		return oci.Image{}, nil
	}
	if img, ok := m.images[id]; ok {
		return img, nil
	}
	img, err := m.api.Image(ctx, id)
	if err != nil {
		return oci.Image{}, err
	}
	m.images[id] = img
	return img, nil
}

// disks reads the boot disks of the machines, and marks them in booted.
func (m *Monitor) disks(ctx context.Context, comp, ad string, out map[string]oci.BootVolume, booted map[string]bool) error {
	list, err := m.api.BootVolumeAttachments(ctx, comp, ad)
	if err != nil {
		return err
	}
	var first error
	for _, a := range list {
		booted[a.BootVolumeID] = booted[a.BootVolumeID] || holds(a.State)
		if a.State != "ATTACHED" {
			continue
		}
		v, err := m.api.BootVolume(ctx, a.BootVolumeID)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		out[a.InstanceID] = v
	}
	return first
}

// save replaces the state file in one step.
func (m *Monitor) save() error {
	data, err := json.MarshalIndent(m.usage, "", " ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(m.stateFile), ".state-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), m.stateFile)
}
