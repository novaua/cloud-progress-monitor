package web

import (
	"strings"
	"testing"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
)

func TestBudget(t *testing.T) {
	r := newRig(t)
	r.login(password)
	m := monitor.Machine{Name: "pc", State: "RUNNING", PriceKnown: true, CostComplete: true, PerDay: 10}
	page := func(spent float64, complete bool, m monitor.Machine) string {
		r.snap = monitor.Snapshot{Updated: r.at, Machines: []monitor.Machine{m}, Spent: spent, SpentComplete: complete}
		w := r.do("GET", "/", nil)
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	if b := page(50, true, m); strings.Contains(b, "in total") {
		t.Error("a budget without the setting")
	}
	r.s.budget = &monitor.Budget{Total: 100, WarnAt: 70, FinishAt: 90, UsedBefore: 5}
	unknown, idle := m, m
	unknown.PriceKnown, idle.PerDay = false, 0
	const warn, finish, over, more = "Over $70.00", "start nothing new", "is used up", "more of the budget may be used"
	for _, c := range []struct {
		name     string
		spent    float64
		complete bool
		m        monitor.Machine
		want     string
		note     string
	}{
		{"little", 10, true, m, "<strong>$15.00</strong> used of $100.00 in total, $85.00 left: about 8 days", ""},
		{"warn", 65, true, m, "$30.00 left: about 3 days", warn},
		{"two days", 75, true, m, "$20.00 left: about 2 days", warn},
		{"finish", 85, true, m, "$10.00 left: about 1 day as", finish},
		{"hours", 90, true, m, "$5.00 left: less than a day", finish},
		{"over", 95, true, m, "$0.00 left.", over},
		{"far over", 300, true, m, "<strong>$305.00</strong> used of $100.00 in total, $0.00 left.", over},
		{"not all known", 10, false, m, "<strong>at least $15.00</strong>", more},
		{"unknown price now", 10, true, unknown, "$85.00 left.", ""},
		{"costs nothing now", 10, true, idle, "$85.00 left.", ""},
	} {
		b := page(c.spent, c.complete, c.m)
		if !strings.Contains(b, c.want) {
			t.Errorf("%s: no %q in\n%s", c.name, c.want, b)
		}
		for _, n := range []string{warn, finish, over, more} {
			if strings.Contains(b, n) != (n == c.note) {
				t.Errorf("%s: note %q: %v", c.name, n, n != c.note)
			}
		}
	}
	if b := page(10, true, m); !strings.Contains(b, "$5.00 of it was used before") {
		t.Error("nothing about the time before")
	}
}
