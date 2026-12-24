package control

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci/ocitest"
)

// Questions that nobody answers don't pile up; the newest still work.
func TestManyQuestions(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("pc-1", "STOPPED", 2, 16, 256)
	first := r.prepare("start", id)
	var last *Op
	for range maxOps {
		r.at = r.at.Add(time.Second)
		op, err := r.Prepare(t.Context(), "start", Key(id))
		if err != nil {
			t.Fatal(err)
		}
		last = op
	}
	if len(r.ops) != maxOps {
		t.Errorf("%d are kept", len(r.ops))
	}
	if _, res := r.Run(t.Context(), first.Token); res.OK {
		t.Error("the oldest is still there")
	}
	if _, res := r.Run(t.Context(), last.Token); !res.OK {
		t.Error(res)
	}
	r.changes("START pc-1")
}

func TestCreateRefusals(t *testing.T) {
	r := newRig(t)
	r.mon.Poll(t.Context())
	for want, change := range map[string]func(*Form){
		"Choose a system":         func(f *Form) { f.System = "x" },
		"Choose a processor type": func(f *Form) { f.Shape = "x" },
		"Choose a network":        func(f *Form) { f.Subnet = "x" },
		"Choose a place":          func(f *Form) { f.Domain = "x" },
	} {
		if _, bad := r.PrepareCreate(t.Context(), form(0, change)); len(bad) != 1 || !strings.Contains(bad[0], want) {
			t.Errorf("%q, want %q", bad, want)
		}
	}
	r.changes()
}

// The action log can't be written: the change is made, and the log says so.
func TestNoActionLog(t *testing.T) {
	r := newRig(t)
	id := r.sim.Add("pc-1", "RUNNING", 2, 16, 256)
	r.logFile = filepath.Join(t.TempDir(), "no", "actions.jsonl")
	op := r.prepare("stop", id)
	if _, res := r.Run(t.Context(), op.Token); !res.OK || r.Recent(5) != nil {
		t.Error(res, r.Recent(5))
	}
	r.changes("SOFTSTOP pc-1")
}

// A long action log is read from its end.
func TestLongActionLog(t *testing.T) {
	r := newRig(t)
	line := `{"time":"2026-12-24T12:00:00Z","action":"stop","machine":"pc-%d","result":"done"}` + "\n"
	var b strings.Builder
	for n := range 2000 {
		fmt.Fprintf(&b, line, n)
	}
	if err := os.WriteFile(r.logFile, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := r.Recent(2); len(l) != 2 || l[0].Name != "pc-1999" || l[1].Name != "pc-1998" {
		t.Errorf("%+v", l)
	}
}

func TestSelfAnswers(t *testing.T) {
	if id, err := Self("none")(t.Context()); id != "" || err != nil {
		t.Error(id, err)
	}
	if id, err := Self("mine")(t.Context()); id != "mine" || err != nil {
		t.Error(id, err)
	}
	if _, err := selfAt("auto", "http://127.0.0.1:1")(t.Context()); err == nil {
		t.Error("no answer was accepted")
	}
}

func TestRunAutoStopEnds(t *testing.T) {
	r := newAutoRig(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r.RunAutoStop(ctx)
	if err := r.SetAutoStop(nil, r.keep, time.Minute); err != nil {
		t.Fatal(err)
	}
	r.RunAutoStop(t.Context()) // nothing to watch
}

// "Keep on" that can't be remembered isn't promised.
func TestKeepOnNotSaved(t *testing.T) {
	r := newAutoRig(t)
	r.pass(1, r.says(false, ""))
	r.keepFile = filepath.Join(t.TempDir(), "no", "keep.json")
	if err := r.KeepOn(Key(r.id), 4); err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Error(err)
	}
	r.pass(15, r.says(false, ""))
	r.changes(stopped)
	if err := r.KeepOn("nobody", 4); err == nil {
		t.Error("an unknown machine was accepted")
	}
}

func TestChoices(t *testing.T) {
	r := newRig(t)
	ch, err := r.Choices(t.Context())
	if err != nil || len(ch.Domains) == 0 || len(ch.Subnets) < 2 {
		t.Fatalf("%+v %v", ch, err)
	}
	for _, s := range ch.Subnets {
		if private := s.Key == Key("sub-priv"); private != strings.Contains(s.Label, "(private, ") {
			t.Errorf("%+v", s)
		}
	}
	r.sim.Add("pc-1", "STOPPED", 2, 16, 256)
	r.sim.Set(func(s *ocitest.Server) { s.Refuse = http.StatusNotFound })
	op := r.prepare("start", r.sim.Add("pc-2", "STOPPED", 1, 1, 50))
	if _, res := r.Run(t.Context(), op.Token); res.OK || !strings.Contains(res.Text, "Oracle refused it") {
		t.Error(res)
	}
}
