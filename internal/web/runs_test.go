package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuns(t *testing.T) {
	r := newRig(t)
	r.s.runsFile = filepath.Join(r.dir, "runs.json")
	set := func(list string) {
		t.Helper()
		if err := os.WriteFile(r.s.runsFile, []byte(`{"runs":[`+list+`]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in := func(d time.Duration) string { return `"` + r.at.Add(d).Format(time.RFC3339) + `"` }
	const h = time.Hour
	ended := `{"name":"the <b>first</b>","start":` + in(-20*h) + `,"end":` + in(-15*h) + `,"why":"the limit was reached","merged":0,"bugsFound":5,"questions":2,"questionsOpen":1,"costUSD":4.5}`
	running := func(rest string) string {
		return `{"name":"second","plannedStart":` + in(-4*h) + `,"start":` + in(-3*h) + rest + `}`
	}
	set(ended + "," + running(`,"plannedEnd":`+in(50*time.Minute)+`,"waits":[{"from":`+in(-2*h)+`,"to":`+in(-1*h)+`,"for":"an answer"}]`))
	if w := r.do("GET", "/runs", nil); w.Code != 303 || strings.Contains(w.Body.String(), "second") {
		t.Errorf("without a login: %d", w.Code)
	}
	r.login(password)
	has := func(path string, want, not []string) {
		t.Helper()
		w := r.do("GET", path, nil)
		b := w.Body.String()
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		for _, s := range want {
			if !strings.Contains(b, s) {
				t.Errorf("%s: %q is missing in\n%s", path, s, b)
			}
		}
		for _, s := range not {
			if strings.Contains(b, s) {
				t.Errorf("%s: %q is in\n%s", path, s, b)
			}
		}
	}
	has("/runs", []string{"the &lt;b&gt;first&lt;/b&gt;", "the limit was reached", "no end noted", ">5 h 0 min</td>", ">0</td>", ">5, not known</td>", "1 open", "$4.50",
		"<strong>50 min left</strong>", "4 h 50 min<small>until", ">2 h 0 min</td>", "1 h 0 min <small>for an answer"}, []string{"should have ended", "can&#39;t be read"})
	has("/", []string{`href="/runs"`, "<strong>second</strong> goes on", "50 min left"}, []string{"&lt;b&gt;"})

	// It waits, is over its time, or has no planned end.
	set(running(`,"plannedEnd":` + in(h) + `,"waits":[{"from":` + in(-h) + `,"for":"the agents' limit"}]`))
	has("/", []string{"waits for the agents&#39; limit", "1 h 0 min left"}, []string{"goes on"})
	set(running(`,"plannedEnd":` + in(-10*time.Minute)))
	has("/", []string{"note busy", "It should have ended 10 min ago"}, []string{" left<"})
	set(running(""))
	has("/", []string{"<strong>second</strong> goes on."}, []string{"left<", "should have ended"})

	// The first page stays quiet about a broken file; the runs' page tells.
	set(`{"name":"x"},` + ended)
	has("/runs", []string{"1 of 2 runs can&#39;t be read", "first"}, nil)
	has("/", []string{`href="/runs"`}, []string{"1 of 2"})
	set("")
	has("/runs", []string{"There are no runs."}, []string{"<table"})
	r.s.runsFile = ""
	has("/runs", []string{"No file for runs is set"}, nil)
	has("/", nil, []string{`href="/runs"`})
}
