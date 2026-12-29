package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// Deletion is what a delete would do.
type Deletion struct {
	Key        string
	DiskGB     float64
	DiskPerDay float64 // USD per 24 h
	DiskKnown  bool
	KeepDisk   bool
}

// The disk's fate must be chosen: neither is a default.
const (
	KeepDisk   = "keep"
	DeleteDisk = "delete"
)

// Delete tells what deleting the machine with this key would mean, or why it
// isn't possible.
func (c *Control) Delete(ctx context.Context, key string) (*Op, error) {
	m, ok := c.machine(func(m monitor.Machine) bool { return Key(m.ID) == key })
	if !ok {
		return nil, errors.New("That machine isn't in the list any more.")
	}
	op := &Op{Kind: "delete", Name: m.Name, id: m.ID, Delete: &Deletion{Key: key}}
	return op, c.allowed(ctx, op)
}

// PrepareDelete checks a delete. typed must be the machine's name.
func (c *Control) PrepareDelete(ctx context.Context, key, typed, disk string) (*Op, error) {
	op, err := c.Delete(ctx, key)
	if err != nil {
		return op, err
	}
	if strings.TrimSpace(typed) != op.Name {
		return op, errors.New("The name you typed isn't the machine's name. Nothing was deleted.")
	}
	if disk != KeepDisk && disk != DeleteDisk {
		return op, errors.New("Choose what happens to the disk. Nothing was deleted.")
	}
	op.Delete.KeepDisk = disk == KeepDisk
	if err := c.allowed(ctx, op); err != nil { // the costs, with this choice
		return op, err
	}
	return c.remember(op), nil
}

func (c *Control) deletable(ctx context.Context, op *Op, m monitor.Machine) error {
	if s := c.mon.Snapshot(); s.Updated.IsZero() || s.Err != "" {
		return errors.New("Oracle's list of machines can't be read now. Nothing was deleted.")
	}
	if err := c.checkSelf(ctx, m.ID); err != nil {
		return err
	}
	if m.State != "RUNNING" && m.State != "STOPPED" {
		return fmt.Errorf("%s can't be deleted now: it is %s.", m.Name, m.State)
	}
	if m.Name != op.Name { // renamed since the name was typed
		return errors.New("The machine's name has changed. Nothing was deleted.")
	}
	d := op.Delete
	d.DiskGB, d.DiskPerDay, d.DiskKnown = m.DiskGB, m.StopPerDay, m.PriceKnown
	// Deleting saves money: it never waits for a price.
	op.Before, op.After = 0, 0
	if before, err := c.committed(op.Token); err == nil && m.PriceKnown {
		op.Before, op.After = before, max(0, before-m.PerDay)
		if d.KeepDisk {
			op.After += m.StopPerDay
		}
	}
	return nil
}

// gone tells whether a machine is deleted or being deleted, by a fresh list.
func (c *Control) gone(ctx context.Context, id string) bool {
	c.mon.Poll(ctx)
	if c.mon.Snapshot().Err != "" {
		return false
	}
	m, listed := c.machine(func(m monitor.Machine) bool { return m.ID == id })
	return !listed || m.State == "TERMINATING" || m.State == "TERMINATED"
}

// terminate sends the delete. It has no retry token at Oracle: a repeat finds
// the machine gone, which is what was asked for.
func (c *Control) terminate(ctx context.Context, op *Op) error {
	err := c.api.Terminate(ctx, op.id, op.Delete.KeepDisk)
	var refused *oci.APIError
	if op.result.Unknown && errors.As(err, &refused) &&
		(refused.Status == http.StatusNotFound || refused.Status == http.StatusConflict) && c.gone(ctx, op.id) {
		return nil
	}
	return err
}

func (op *Op) deleted() string {
	if op.Delete.KeepDisk {
		return "Oracle is deleting " + op.Name + ". Its disk is kept and still costs money. This page doesn't show it: find it in the Oracle console under boot volumes."
	}
	return "Oracle is deleting " + op.Name + " and its disk."
}
