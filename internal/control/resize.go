package control

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
)

// Resizing is what another size would mean.
type Resizing struct {
	Key, Shape          string
	OldOCPUs, OldGB     float64
	OCPUs, MemoryGB     int
	MaxOCPU             int
	OldRunning, Running float64 // USD per 24 h
	Stopped             float64
	AllRunning          float64 // all machines, with this one running
}

// size is what a machine was asked to become, until the list shows it.
type size struct {
	ocpus, memory float64
	until         time.Time
}

// Resize tells whether the machine with this key can get another size, and
// its present one.
func (c *Control) Resize(ctx context.Context, key string) (*Op, error) {
	m, ok := c.machine(func(m monitor.Machine) bool { return Key(m.ID) == key })
	if !ok {
		return nil, errors.New("That machine isn't in the list any more.")
	}
	op := &Op{Kind: "resize", Name: m.Name, id: m.ID, Resize: &Resizing{Key: key, OldOCPUs: m.OCPUs, OldGB: m.MemoryGB}}
	return op, c.resizable(op, m)
}

// PrepareResize checks a new size, as typed.
func (c *Control) PrepareResize(ctx context.Context, key, ocpus, memory string) (*Op, error) {
	op, err := c.Resize(ctx, key)
	if err != nil {
		return op, err
	}
	z := op.Resize
	if z.OCPUs, err = whole("OCPUs", ocpus, 1, z.MaxOCPU); err != nil {
		return op, err
	}
	if z.MemoryGB, err = whole("Memory", memory, 1, maxMemory); err != nil {
		return op, err
	}
	if !memoryFits(z.OCPUs, z.MemoryGB) {
		return op, errMemory
	}
	if float64(z.OCPUs) == z.OldOCPUs && float64(z.MemoryGB) == z.OldGB {
		return op, fmt.Errorf("%s has that size already.", op.Name)
	}
	if err := c.allowed(ctx, op); err != nil {
		return op, err
	}
	return c.remember(op), nil
}

// resizable checks the machine as it is now and, once a size is chosen, sets
// the prices.
func (c *Control) resizable(op *Op, m monitor.Machine) error {
	if s := c.mon.Snapshot(); s.Updated.IsZero() || s.Err != "" {
		return errors.New("Oracle's list of machines can't be read now. Nothing was changed.")
	}
	if m.State != "STOPPED" {
		return fmt.Errorf("%s can't be resized now: it is %s. Stop it first.", m.Name, m.State)
	}
	if err := c.settled(m); err != nil {
		return err
	}
	z := op.Resize
	shape := slices.IndexFunc(Shapes, func(s Shape) bool { return s.Name == m.Shape })
	if shape < 0 {
		return fmt.Errorf("The size of a %s machine can't be changed here.", m.Shape)
	}
	if !m.PriceKnown {
		return fmt.Errorf("The price of %s isn't known, so the cost limit can't be checked. Nothing was changed.", m.Name)
	}
	if m.Name != op.Name || m.OCPUs != z.OldOCPUs || m.MemoryGB != z.OldGB {
		return errors.New("The machine was changed meanwhile. Nothing was changed from here.")
	}
	z.Shape, z.MaxOCPU, z.OldRunning, z.Stopped = m.Shape, Shapes[shape].MaxOCPU, m.RunPerDay, m.StopPerDay
	if z.OCPUs == 0 {
		return nil
	}
	os := ""
	if m.Windows() {
		os = "Windows"
	}
	compute, _, known := c.mon.Prices().PerDay(m.Shape, os, z.OCPUs, z.MemoryGB, 0, 0)
	if !known {
		return errors.New("The price of this processor type isn't known: add it to prices in the config.")
	}
	z.Running = compute + m.StopPerDay
	before, err := c.committed(op.Token)
	if err != nil {
		return err
	}
	op.Before, op.After = before, before // it stays stopped
	z.AllRunning = before + z.Running - m.StopPerDay
	if z.Running > z.OldRunning && z.AllRunning > c.maxPerDay+0.005 {
		return fmt.Errorf("With %s running at that size, all machines and drives would cost $%.2f per 24 h, over your limit of $%.2f. Nothing was changed.", op.Name, z.AllRunning, c.maxPerDay)
	}
	return nil
}

// settled refuses a machine whose new size isn't in the list yet: its price
// would be the old one.
func (c *Control) settled(m monitor.Machine) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := c.sizes[m.ID]
	if !ok {
		return nil
	}
	if m.OCPUs == s.ocpus && m.MemoryGB == s.memory || !c.now().Before(s.until) {
		delete(c.sizes, m.ID)
		return nil
	}
	return fmt.Errorf("%s is being resized and Oracle doesn't show the new size yet. Try again in a minute.", m.Name)
}

func (c *Control) expectSize(op *Op) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sizes[op.id] = size{float64(op.Resize.OCPUs), float64(op.Resize.MemoryGB), c.now().Add(reserveTime)}
}

func (c *Control) forgetSize(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sizes, id)
}

func (z *Resizing) String() string {
	return strings.Join([]string{fmt.Sprintf("%g OCPU, %g GB", z.OldOCPUs, z.OldGB), fmt.Sprintf("%d OCPU, %d GB", z.OCPUs, z.MemoryGB)}, " to ")
}
