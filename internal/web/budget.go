package web

import "github.com/novaua/cloud-progress-monitor/internal/monitor"

// budgetData is the budget as the page shows it.
type budgetData struct {
	monitor.Budget
	Used, Left float64
	Complete   bool // false: more than Used may be used
	HasDays    bool // the present cost per day is known, and not zero
	Days       int  // full days that Left lasts
}

func newBudget(b monitor.Budget, d *pageData) *budgetData {
	v := &budgetData{Budget: b, Used: b.UsedBefore + d.Spent, Complete: d.SpentComplete}
	v.Left = max(0, b.Total-v.Used)
	if d.Exact && d.PerDay > 0 {
		v.HasDays, v.Days = true, int(min(v.Left/d.PerDay, 9999))
	}
	return v
}

// Level is "over", "finish", "warn" or empty.
func (b *budgetData) Level() string {
	switch {
	case b.Used >= b.Total:
		return "over"
	case b.Used >= b.FinishAt:
		return "finish"
	case b.Used >= b.WarnAt:
		return "warn"
	}
	return ""
}
