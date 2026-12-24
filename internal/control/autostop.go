package control

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
)

// AutoStop is the owner's standing order for one machine: stop it when its
// activity file has said for so long that nothing runs on it. It is the only
// change that is sent without a question.
type AutoStop struct {
	Machine  string `json:"machine"` // its name
	After    int    `json:"afterMinutes"`
	Activity string `json:"activity"` // a file; see activity
}

// ValidAutoStop tells what is wrong with the settings.
func ValidAutoStop(rules []AutoStop) error {
	seen := map[string]bool{}
	for _, r := range rules {
		switch {
		case r.Machine == "":
			return errors.New("autoStop: a machine's name is missing")
		case seen[r.Machine]:
			return fmt.Errorf("autoStop: %s is there twice", r.Machine)
		case r.After < 5 || r.After > 24*60:
			return fmt.Errorf("autoStop: afterMinutes of %s must be from 5 to 1440", r.Machine)
		case r.Activity == "":
			return fmt.Errorf("autoStop: the activity file of %s is missing", r.Machine)
		}
		seen[r.Machine] = true
	}
	return nil
}

const (
	activityOld = 5 * time.Minute  // an older answer says nothing
	autoRetry   = 10 * time.Minute // after a stop that didn't work
	listOld     = 5 * time.Minute
)

// activity is what another program writes about a machine, again and again.
type activity struct {
	Checked time.Time `json:"checked"`
	Busy    *bool     `json:"busy"`
	Why     string    `json:"why"` // for people
}

type autoState struct {
	idleSince time.Time // zero: busy, or not known
	checked   time.Time // the last report: idle time counts up to it, not to now
	why       string
	problem   string // why it isn't known
	tried     time.Time
}

// AutoStatus is how a machine's automatic stop stands, for the page.
type AutoStatus struct {
	After   time.Duration
	Idle    bool
	For     time.Duration // idle, as it counts
	Why     string
	Problem string    // the activity isn't known, so it isn't stopped
	Kept    time.Time // it stays on until then; zero: no
}

// SetAutoStop sets the machines that may be stopped without a question. What
// is kept on is remembered in keepFile. Call it before anything else.
func (c *Control) SetAutoStop(rules []AutoStop, keepFile string) error {
	if err := ValidAutoStop(rules); err != nil {
		return err
	}
	c.auto, c.keepFile, c.kept, c.autoStates = rules, keepFile, map[string]time.Time{}, map[string]autoState{}
	data, err := os.ReadFile(keepFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err == nil {
		err = json.Unmarshal(data, &c.kept)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", keepFile, err)
	}
	if c.kept == nil {
		c.kept = map[string]time.Time{}
	}
	return nil
}

// RunAutoStop checks the machines every minute until ctx ends.
func (c *Control) RunAutoStop(ctx context.Context) {
	if len(c.auto) == 0 {
		return
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.CheckAutoStop(ctx)
		}
	}
}

// CheckAutoStop looks once, and stops what is due.
func (c *Control) CheckAutoStop(ctx context.Context) {
	s := c.mon.Snapshot()
	listed := s.Err == "" && c.now().Sub(s.Updated) <= listOld
	for _, r := range c.auto {
		m, one := only(s.Machines, r.Machine)
		c.mu.Lock()
		st := c.autoStates[r.Machine]
		if !listed || !one || m.State != "RUNNING" {
			c.autoStates[r.Machine] = autoState{tried: st.tried}
			c.mu.Unlock()
			continue
		}
		now := c.now()
		a, err := readActivity(r.Activity, now)
		st.checked, st.why, st.problem = a.Checked, a.Why, ""
		switch {
		case err != nil:
			st.idleSince, st.problem = time.Time{}, err.Error()
		case *a.Busy:
			st.idleSince = time.Time{}
		case st.idleSince.IsZero():
			st.idleSince = a.Checked
		}
		c.autoStates[r.Machine] = st
		idle := c.idleFor(m, st)
		due := idle >= r.after() && now.Sub(st.tried) >= autoRetry
		if due {
			st.tried = now
			c.autoStates[r.Machine] = st
		}
		c.mu.Unlock()
		if due {
			c.stopIdle(ctx, m, fmt.Sprintf("by itself, idle for %d min: %s", int(idle.Minutes()), cmp.Or(a.Why, "nothing runs")))
		}
	}
}

func (r AutoStop) after() time.Duration { return time.Duration(r.After) * time.Minute }

// idleFor is how long a machine counts as idle: not from before it was
// started, nor while it was to be kept on. c.mu is held.
func (c *Control) idleFor(m monitor.Machine, st autoState) time.Duration {
	if st.idleSince.IsZero() {
		return 0
	}
	from := st.idleSince
	for _, t := range []time.Time{m.RunningSince, c.kept[Key(m.ID)]} {
		if t.After(from) {
			from = t
		}
	}
	return max(0, st.checked.Sub(from))
}

func (c *Control) stopIdle(ctx context.Context, m monitor.Machine, why string) {
	// The end of the program must not cut off a change halfway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	op := &Op{Kind: "stop", Name: m.Name, id: m.ID, auto: why}
	if err := c.allowed(ctx, op); err != nil {
		c.record(op, "refused", why+". "+err.Error())
		return
	}
	c.Run(ctx, c.remember(op).Token)
}

// only finds the machine with a name, if there is exactly one.
func only(list []monitor.Machine, name string) (found monitor.Machine, ok bool) {
	for _, m := range list {
		if m.Name != name || m.State == "TERMINATED" {
			continue
		}
		if ok {
			return monitor.Machine{}, false
		}
		found, ok = m, true
	}
	return found, ok
}

func readActivity(file string, now time.Time) (a activity, err error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return a, errors.New("nothing reports its activity")
	}
	if err != nil {
		return a, errors.New("its activity can't be read")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4<<10))
	if err != nil || json.Unmarshal(data, &a) != nil || a.Busy == nil || a.Checked.IsZero() {
		return a, errors.New("its activity can't be read")
	}
	if age := now.Sub(a.Checked); age > activityOld || age < -time.Minute {
		return a, errors.New("the report of its activity is old")
	}
	a.Why = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, a.Why)
	if r := []rune(a.Why); len(r) > 100 {
		a.Why = string(r[:100])
	}
	return a, nil
}

// AutoStatus tells about a machine; false: it is never stopped by itself.
func (c *Control) AutoStatus(m monitor.Machine) (AutoStatus, bool) {
	for _, r := range c.auto {
		if r.Machine != m.Name || m.State != "RUNNING" {
			continue
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		now, st := c.now(), c.autoStates[r.Machine]
		a := AutoStatus{After: r.after(), Idle: !st.idleSince.IsZero(), For: c.idleFor(m, st), Why: st.why, Problem: st.problem}
		if k := c.kept[Key(m.ID)]; k.After(now) {
			a.Kept = k
		}
		return a, true
	}
	return AutoStatus{}, false
}

// KeepOn keeps a machine from being stopped by itself for some hours; 0 ends
// that.
func (c *Control) KeepOn(key string, hours int) error {
	if hours < 0 || hours > 24 {
		return errors.New("A machine can be kept on for 24 hours at most.")
	}
	m, ok := c.machine(func(m monitor.Machine) bool { return Key(m.ID) == key })
	if !ok {
		return errors.New("That machine isn't in the list any more.")
	}
	if _, ok := c.AutoStatus(m); !ok {
		return fmt.Errorf("%s isn't stopped by itself, or doesn't run.", m.Name)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now, next := c.now(), maps.Clone(c.kept)
	maps.DeleteFunc(next, func(_ string, t time.Time) bool { return now.Sub(t) > 24*time.Hour })
	// 0 hours: from now on, idle time counts anew.
	next[key] = now.Add(time.Duration(hours) * time.Hour).UTC()
	if err := writeJSON(c.keepFile, next); err != nil {
		return fmt.Errorf("That can't be remembered (%w), so nothing was changed.", err)
	}
	c.kept = next
	return nil
}

// writeJSON replaces a file in one step.
func writeJSON(file string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".keep-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}
