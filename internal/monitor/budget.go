package monitor

import (
	"errors"
	"time"
)

// Budget is the money for all machines and drives together, for good, in USD. It only
// makes the page warn: nothing is refused or stopped because of it.
type Budget struct {
	Total      float64 `json:"total"`
	WarnAt     float64 `json:"warnAt"`
	FinishAt   float64 `json:"finishAt"`   // start nothing new
	UsedBefore float64 `json:"usedBefore"` // before the monitor counted
}

// Check tells what is wrong with the settings.
func (b Budget) Check() error {
	if b.UsedBefore < 0 {
		return errors.New("budget: usedBefore must not be negative")
	}
	if !(0 < b.WarnAt && b.WarnAt <= b.FinishAt && b.FinishAt <= b.Total) {
		return errors.New("budget: it needs warnAt, finishAt and total, each at least as high as the one before")
	}
	return nil
}

// gone is the key in the state file for the costs of all forgotten machines.
const gone = "gone"

// forgetOld drops machines that disappeared long ago, and keeps their costs.
func (m *Monitor) forgetOld(now time.Time) {
	for id, u := range m.usage {
		if id == gone || now.Sub(u.LastSeen) <= forget {
			continue
		}
		delete(m.usage, id)
		g := m.usage[gone]
		if g == nil {
			g = &usage{FirstSeen: u.FirstSeen, State: terminated}
			m.usage[gone] = g
		}
		if u.FirstSeen.Before(g.FirstSeen) {
			g.FirstSeen = u.FirstSeen
		}
		g.LastSeen = now
		g.RunningSec += u.RunningSec
		g.Cost += u.Cost
		g.CostPartial = g.CostPartial || !u.complete() || !closed(u.State)
	}
}

// spent adds up the costs of all machines and drives ever seen. It isn't
// complete when some time had no known price, or one of them disappeared while it still cost
// money: nobody knows for how long.
func (m *Monitor) spent(now time.Time) (sum float64, complete bool) {
	complete = true
	for id, u := range m.usage {
		sum += u.Cost
		if !u.complete() || id != gone && !u.LastSeen.Equal(now) && !closed(u.State) {
			complete = false
		}
	}
	return sum, complete
}

func ended(state string) bool { return state == terminated || state == "TERMINATING" }
