package runs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func at(hhmm string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", "2026-12-23 "+hhmm)
	if err != nil {
		panic(err)
	}
	return t
}

func write(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "runs.json")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

const (
	done = `{"name":"first","start":"2026-12-23T01:00:00Z","end":"2026-12-23T05:00:00Z","why":"nothing\u0007 left","waits":[
		{"from":"2026-12-23T02:00:00Z","to":"2026-12-23T02:30:00Z","for":"the limit"},
		{"from":"2026-12-23T03:00:00Z","to":"2026-12-23T03:15:00Z","for":"an answer"},
		{"from":"2026-12-23T04:00:00Z","to":"2026-12-23T04:30:00Z","for":"the limit"}],"merged":0,"costUSD":1.5}`
	open = `{"name":"second","plannedEnd":"2026-12-23T12:00:00Z","start":"2026-12-23T06:00:00Z","waits":[{"from":"2026-12-23T09:00:00Z","for":"an answer"}]}`
)

func TestRead(t *testing.T) {
	list, err := Read(write(t, `{"runs":[`+done+`,`+open+`]}`))
	if err != nil || len(list) != 2 {
		t.Fatalf("%+v %v", list, err)
	}
	now := at("10:00")
	r := list[0] // the newest first
	if r.Name != "second" || !r.On() || r.WaitsFor() != "an answer" || r.Left(now) != 2*time.Hour || r.Worked(now) != 3*time.Hour || r.Merged != nil {
		t.Errorf("the open one: %+v, worked %v", r, r.Worked(now))
	}
	if w := r.Waited(now); !slices.Equal(w, []Waited{{"an answer", time.Hour}}) {
		t.Errorf("it waited %v", w)
	}
	if r.Left(at("13:00")) != -time.Hour {
		t.Error("past its end")
	}
	r = list[1]
	if r.On() || r.WaitsFor() != "" || r.Why != "nothing left" || r.Worked(now) != 2*time.Hour+45*time.Minute || r.Merged == nil || *r.Merged != 0 || *r.CostUSD != 1.5 || r.BugsFound != nil {
		t.Errorf("the ended one: %+v, worked %v", r, r.Worked(now))
	}
	if w := r.Waited(now); !slices.Equal(w, []Waited{{"the limit", time.Hour}, {"an answer", 15 * time.Minute}}) {
		t.Errorf("it waited %v", w)
	}
}

// What can't be is left out and counted; the others are shown.
func TestReadBad(t *testing.T) {
	const start = `"name":"x","start":"2026-12-23T06:00:00Z"`
	for what, r := range map[string]string{
		"no name":                `{"start":"2026-12-23T06:00:00Z"}`,
		"no start":               `{"name":"x"}`,
		"a time that is none":    `{"name":"x","start":"yesterday"}`,
		"ends before its start":  `{` + start + `,"end":"2026-12-23T05:00:00Z"}`,
		"planned before":         `{` + start + `,"plannedEnd":"2026-12-23T05:00:00Z"}`,
		"a wait for nothing":     `{` + start + `,"waits":[{"from":"2026-12-23T07:00:00Z"}]}`,
		"a wait before":          `{` + start + `,"waits":[{"from":"2026-12-23T05:00:00Z","for":"y"}]}`,
		"a wait backwards":       `{` + start + `,"waits":[{"from":"2026-12-23T07:00:00Z","to":"2026-12-23T06:30:00Z","for":"y"}]}`,
		"waits that overlap":     `{` + start + `,"waits":[{"from":"2026-12-23T07:00:00Z","to":"2026-12-23T08:00:00Z","for":"y"},{"from":"2026-12-23T07:30:00Z","for":"y"}]}`,
		"an open wait, not last": `{` + start + `,"waits":[{"from":"2026-12-23T07:00:00Z","for":"y"},{"from":"2026-12-23T08:00:00Z","for":"y"}]}`,
		"ended, but it waits":    `{` + start + `,"end":"2026-12-23T09:00:00Z","waits":[{"from":"2026-12-23T07:00:00Z","for":"y"}]}`,
		"waits after its end":    `{` + start + `,"end":"2026-12-23T09:00:00Z","waits":[{"from":"2026-12-23T07:00:00Z","to":"2026-12-23T10:00:00Z","for":"y"}]}`,
		"minus one":              `{` + start + `,"merged":-1}`,
		"negative costs":         `{` + start + `,"costUSD":-0.5}`,
	} {
		list, err := Read(write(t, `{"runs":[`+r+`,`+done+`]}`))
		if len(list) != 1 || list[0].Name != "first" || err == nil || !strings.Contains(err.Error(), "1 of 2") {
			t.Errorf("%s: %+v %v", what, list, err)
		}
	}
}

func TestReadFile(t *testing.T) {
	for what, file := range map[string]string{"none": "", "not there": filepath.Join(t.TempDir(), "x"), "no runs": write(t, `{}`)} {
		if list, err := Read(file); len(list) != 0 || err != nil {
			t.Errorf("%s: %v %v", what, list, err)
		}
	}
	for what, file := range map[string]string{"a folder": t.TempDir(), "cut off": write(t, `{"runs":[`), "too long": write(t, strings.Repeat(" ", maxFile+1))} {
		if list, err := Read(file); len(list) != 0 || err == nil || strings.Contains(err.Error(), file) {
			t.Errorf("%s: %v %v", what, list, err)
		}
	}
	list, err := Read(write(t, `{"runs":[{"name":"`+strings.Repeat("é", 500)+`","start":"2026-12-23T06:00:00Z"}]}`))
	if err != nil || len([]rune(list[0].Name)) != maxText+1 {
		t.Errorf("a long name: %v", err)
	}
}
