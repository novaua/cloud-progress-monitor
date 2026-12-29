// Package runs reads the file in which another program notes its runs: work of
// an agreed length, such as a sprint of agents, with the times it had to wait.
package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	maxFile = 1 << 20
	maxText = 200
)

// Run is one of them. A number that is nil isn't known.
type Run struct {
	Name         string    `json:"name"`
	PlannedStart time.Time `json:"plannedStart"` // may be zero
	PlannedEnd   time.Time `json:"plannedEnd"`   // may be zero
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"` // zero: it goes on
	Why          string    `json:"why"` // why it ended
	Waits        []Wait    `json:"waits"`

	Merged    *int     `json:"merged"` // pull requests
	BugsFound *int     `json:"bugsFound"`
	BugsFixed *int     `json:"bugsFixed"`
	Questions *int     `json:"questions"` // asked in it
	Open      *int     `json:"questionsOpen"`
	CostUSD   *float64 `json:"costUSD"`
}

// Wait is a time in which nothing was worked on.
type Wait struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"` // zero: it still waits
	For  string    `json:"for"`
}

// Waited is how long a run waited for one thing.
type Waited struct {
	For  string
	Time time.Duration
}

// On tells whether it goes on.
func (r Run) On() bool { return r.End.IsZero() }

func (r Run) until(now time.Time) time.Time {
	if r.On() {
		return now
	}
	return r.End
}

// Left is the time to the planned end, negative after it.
func (r Run) Left(now time.Time) time.Duration { return r.PlannedEnd.Sub(now) }

// WaitsFor is what it waits for now, or "".
func (r Run) WaitsFor() string {
	if n := len(r.Waits); r.On() && n > 0 && r.Waits[n-1].To.IsZero() {
		return r.Waits[n-1].For
	}
	return ""
}

// Waited adds the waits up by what they were for, in the order they came.
func (r Run) Waited(now time.Time) []Waited {
	var out []Waited
	for _, w := range r.Waits {
		to := w.To
		if to.IsZero() {
			to = now
		}
		i := slices.IndexFunc(out, func(o Waited) bool { return o.For == w.For })
		if i < 0 {
			i, out = len(out), append(out, Waited{For: w.For})
		}
		out[i].Time += max(0, to.Sub(w.From))
	}
	return out
}

// Worked is the run's time without its waits.
func (r Run) Worked(now time.Time) time.Duration {
	d := r.until(now).Sub(r.Start)
	for _, w := range r.Waited(now) {
		d -= w.Time
	}
	return max(0, d)
}

// check finds what can't be: its times would add up to nonsense.
func (r Run) check() error {
	switch {
	case r.Name == "" || r.Start.IsZero():
		return errors.New("no name or start")
	case !r.On() && r.End.Before(r.Start):
		return errors.New("it ends before its start")
	case !r.PlannedEnd.IsZero() && r.PlannedEnd.Before(r.Start):
		return errors.New("its planned end is before its start")
	}
	last := r.Start
	for i, w := range r.Waits {
		open := w.To.IsZero()
		switch {
		case w.For == "" || w.From.Before(last):
			return errors.New("a wait without a reason, or not after the one before")
		case open && (!r.On() || i < len(r.Waits)-1):
			return errors.New("a wait without an end")
		case !open && (w.To.Before(w.From) || !r.On() && w.To.After(r.End)):
			return errors.New("a wait that ends too early or too late")
		}
		last = w.To
	}
	for _, n := range []*int{r.Merged, r.BugsFound, r.BugsFixed, r.Questions, r.Open} {
		if n != nil && *n < 0 {
			return errors.New("a number under 0")
		}
	}
	if r.CostUSD != nil && *r.CostUSD < 0 {
		return errors.New("costs under 0")
	}
	return nil
}

// Read reads the file: the newest run first. One that isn't there has none. An
// error is for the page; the runs that could be read come with it.
func Read(file string) ([]Run, error) {
	if file == "" {
		return nil, nil
	}
	unreadable := errors.New("The runs can't be read.")
	fi, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxFile { // a pipe would block
		return nil, unreadable
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, unreadable
	}
	defer f.Close()
	var list struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if json.NewDecoder(io.LimitReader(f, maxFile)).Decode(&list) != nil {
		return nil, unreadable
	}
	var out []Run
	bad := 0
	for _, raw := range list.Runs {
		var r Run
		if json.Unmarshal(raw, &r) != nil {
			bad++
			continue
		}
		r.Name, r.Why = clean(r.Name), clean(r.Why)
		for i := range r.Waits {
			r.Waits[i].For = clean(r.Waits[i].For)
		}
		if r.check() != nil {
			bad++
			continue
		}
		out = append(out, r)
	}
	slices.SortStableFunc(out, func(a, b Run) int { return b.Start.Compare(a.Start) })
	if bad > 0 {
		return out, fmt.Errorf("%d of %d runs can't be read, and are missing here.", bad, len(list.Runs))
	}
	return out, nil
}

func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "…"
	}
	return s
}
