package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.json")
	load := func(s string) (*config, error) {
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return loadConfig(file)
	}
	const paths = `"ociConfig":"/x/oci","stateFile":"state.json","passwordFile":"password"`
	c, err := load(`{` + paths + `}`)
	if err != nil || c.Listen != "127.0.0.1:8780" || c.PollSeconds != 60 || c.MaxPerDay != 20 || c.OCIConfig != "/x/oci" ||
		c.StateFile != filepath.Join(filepath.Dir(file), "state.json") || c.Prices.WindowsOCPU == 0 {
		t.Fatalf("%+v %v", c, err)
	}
	// A price of one's own keeps the others.
	c, err = load(`{` + paths + `,"prices":{"shapes":{"X":{"ocpu":1}}}}`)
	if err != nil || c.Prices.Shapes["X"].OCPU != 1 || c.Prices.Shapes["VM.Standard.E5.Flex"].OCPU == 0 || c.Prices.WindowsOCPU == 0 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err := load(`{` + paths + `,"sshHost":"me@bridge.example"}`); err != nil || c.SSHHost != "me@bridge.example" {
		t.Errorf("sshHost: %v", err)
	}
	if c, err := load(`{` + paths + `,"projects":[{"name":"a","url":"git@git.example:me/a.git","key":"projects/a"}]}`); err != nil ||
		c.Projects[0].Key != filepath.Join(filepath.Dir(file), "projects/a") || c.ProjectsDir != filepath.Join(filepath.Dir(file), "projects") {
		t.Errorf("projects: %+v %v", c, err)
	}
	if c, err := load(`{` + paths + `,"budget":{"total":100,"warnAt":70,"finishAt":90}}`); err != nil || c.Budget.Total != 100 || c.Budget.UsedBefore != 0 {
		t.Errorf("budget: %v", err)
	}
	const stop = `{"machine":"pc-1","afterMinutes":15,"activity":"pc-1.json"}`
	if c, err := load(`{` + paths + `,"newsFile":"news.jsonl","runsFile":"runs.json"}`); err != nil || c.NewsFile != filepath.Join(filepath.Dir(file), "news.jsonl") || c.RunsFile != filepath.Join(filepath.Dir(file), "runs.json") {
		t.Errorf("newsFile, runsFile: %v", err)
	}
	if c, err := load(`{` + paths + `,"autoStop":[` + stop + `]}`); err != nil || c.AutoStop[0].Activity != filepath.Join(filepath.Dir(file), "pc-1.json") {
		t.Errorf("autoStop: %v", err)
	}
	if c, err := load(`{` + paths + `,"freeMachines":["tiny"]}`); err != nil || len(c.FreeMachines) != 1 {
		t.Errorf("freeMachines: %v", err)
	}
	for _, bad := range []string{`{}`, `{` + paths + `,"freeMachines":[""]}`, `{` + paths + `,"listen":"0.0.0.0:8780"}`, `{` + paths + `,"listen":":8780"}`,
		`{` + paths + `,"pollSeconds":1}`, `{` + paths + `,"typo":1}`, `{` + paths + `,"sshHost":"-oProxyCommand=x"}`, `{` + paths + `,"sshHost":"a@b; x"}`, `{` + paths + `,"projects":[{"name":"a","url":"ext::x"}]}`,
		`{` + paths + `,"budget":{"total":100}}`, `{` + paths + `,"budget":{"total":100,"warnAt":90,"finishAt":70}}`,
		`{` + paths + `,"budget":{"total":100,"warnAt":70,"finishAt":90,"usedBefore":-1}}`,
		`{` + paths + `,"autoStop":[` + stop + `,` + stop + `]}`, `{` + paths + `,"autoStop":[{"machine":"pc-1","afterMinutes":1,"activity":"a"}]}`,
		`{` + paths + `,"autoStop":[{"machine":"pc-1","afterMinutes":15}]}`,
		`{` + paths + `} x`} {
		if _, err := load(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
