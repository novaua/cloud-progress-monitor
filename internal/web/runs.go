package web

import (
	"net/http"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/runs"
)

type runsData struct {
	Runs []runData
	Err  string
	Set  bool // a file is named in the config
}

// runData is a run as it is now.
type runData struct {
	runs.Run
	Worked time.Duration
	Waited []runs.Waited
	Length time.Duration // planned; 0: not known
	Left   time.Duration // to the planned end
	Late   time.Duration // since the planned end, if it goes on
}

func (s *server) runList() ([]runData, error) {
	list, err := runs.Read(s.runsFile)
	now := s.now()
	out := make([]runData, len(list))
	for i, r := range list {
		d := runData{Run: r, Worked: r.Worked(now), Waited: r.Waited(now)}
		if !r.PlannedEnd.IsZero() {
			from := r.PlannedStart
			if from.IsZero() {
				from = r.Start
			}
			d.Length = max(0, r.PlannedEnd.Sub(from))
			if left := r.Left(now); r.On() && left > 0 {
				d.Left = left
			} else if r.On() {
				d.Late = -left
			}
		}
		out[i] = d
	}
	return out, err
}

func (s *server) runsPage(w http.ResponseWriter, r *http.Request) {
	list, err := s.runList()
	d := runsData{Runs: list, Set: s.runsFile != ""}
	if err != nil {
		d.Err = err.Error()
	}
	w.Header().Set("Refresh", "30")
	s.render(w, http.StatusOK, "runs.html", d)
}
