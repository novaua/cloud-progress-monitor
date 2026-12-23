// Package projects reads how far projects are from their Git repositories.
// Fetch runs Git, in a process of its own; the page only reads its report.
package projects

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Project is one entry of the config.
type Project struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Branch   string `json:"branch"`   // main
	Key      string `json:"key"`      // SSH key file; a known_hosts file must be beside it
	Tasks    string `json:"tasks"`    // folder with the task files: .task
	Progress string `json:"progress"` // file with a "Next" heading: PROGRESS.md
}

var (
	// No options, no remote helpers, no password in an address.
	urlForm    = regexp.MustCompile(`^(https://[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?/|ssh://([A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]+)?/|[A-Za-z0-9_][A-Za-z0-9_.-]*@[A-Za-z0-9][A-Za-z0-9.-]*:|/)[A-Za-z0-9_./~-]+$`)
	branchForm = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
	pathForm   = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._/-]*$`)
	keyForm    = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`) // it becomes part of a command line
)

// Check fills in the defaults and refuses what isn't safe to give to Git.
// A relative key file starts at dir.
func Check(list []Project, dir string) error {
	seen := map[string]bool{}
	for n := range list {
		p := &list[n]
		for _, d := range []struct {
			v   *string
			def string
		}{{&p.Branch, "main"}, {&p.Tasks, ".task"}, {&p.Progress, "PROGRESS.md"}} {
			if *d.v == "" {
				*d.v = d.def
			}
		}
		if p.Key != "" && !filepath.IsAbs(p.Key) {
			p.Key = filepath.Join(dir, p.Key)
		}
		bad := ""
		switch {
		case p.Name == "" || len(p.Name) > 60 || clean(p.Name, 60) != p.Name:
			return fmt.Errorf("project %d needs a name of at most 60 characters", n+1)
		case seen[p.Name]:
			bad = "name is used twice"
		case !urlForm.MatchString(p.URL):
			bad = "url must be an https or ssh address without a password, or an absolute path"
		case !branchForm.MatchString(p.Branch) || strings.Contains(p.Branch, ".."):
			bad = "branch isn't a branch name"
		case !pathForm.MatchString(p.Tasks) || !pathForm.MatchString(p.Progress) || strings.Contains(p.Tasks+"/"+p.Progress, ".."):
			bad = "tasks and progress must be paths inside the repository"
		case p.Key != "" && !keyForm.MatchString(p.Key):
			bad = "key must be a path of letters, digits and . _ -"
		}
		if bad != "" {
			return fmt.Errorf("project %q: %s", p.Name, bad)
		}
		seen[p.Name] = true
	}
	return nil
}

// Status is what is known about one project.
type Status struct {
	Name       string      `json:"name"`
	Read       time.Time   `json:"read,omitzero"` // the last good fetch
	Err        string      `json:"err,omitempty"` // of a later one
	Warnings   []string    `json:"warnings,omitempty"`
	Milestones []Milestone `json:"milestones,omitempty"`
	Total      Milestone   `json:"total"`
	Tasks      []Task      `json:"tasks,omitempty"` // not done
	Next       string      `json:"next,omitempty"`
	Commits    []Commit    `json:"commits,omitempty"`
	Branches   []Commit    `json:"branches,omitempty"` // not merged
}

// Milestone counts tasks and bugs, not epics or dropped ones.
type Milestone struct {
	Name    string `json:"name,omitempty"`
	Done    int    `json:"done"`
	Active  int    `json:"active"`  // in progress
	Waiting int    `json:"waiting"` // blocked, or to be discussed
	Open    int    `json:"open"`
}

func (m Milestone) All() int { return m.Done + m.Active + m.Waiting + m.Open }

type Task struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Milestone string `json:"milestone,omitempty"`
	Status    string `json:"status"`
	Priority  string `json:"priority,omitempty"`
}

// Commit is a commit, or a branch with its newest one.
type Commit struct {
	Name string    `json:"name"` // short hash, or the branch
	Time time.Time `json:"time"`
	Text string    `json:"text"`
}

func reportFile(dir string, p Project) string {
	h := sha256.Sum256([]byte(p.Name + "\n" + p.URL))
	return filepath.Join(dir, hex.EncodeToString(h[:8])+".json")
}

func load(dir string, p Project) (Status, error) {
	s := Status{Name: p.Name}
	data, err := os.ReadFile(reportFile(dir, p))
	if err != nil {
		return s, err
	}
	err = json.Unmarshal(data, &s)
	s.Name = p.Name
	return s, err
}

// Read returns the reports of the configured projects.
func Read(dir string, list []Project) []Status {
	var out []Status
	for _, p := range list {
		s, err := load(dir, p)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			s.Err = "It hasn't been read yet."
		case err != nil:
			s = Status{Name: p.Name, Err: "Its report can't be read; see cloudmon-fetch in the system log."}
		}
		out = append(out, s)
	}
	return out
}
