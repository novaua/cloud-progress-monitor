package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	fetchTime = 4 * time.Minute // one project
	maxOut    = 16 << 20        // one Git command
	maxFile   = 64 << 10        // one task file
	maxNotes  = 1 << 20         // the progress file
	maxTasks  = 3000
)

// Fetch updates the clones and reports of all projects. One that fails keeps
// its last report, with the error.
func Fetch(ctx context.Context, dir string, list []Project) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	var errs []error
	for _, p := range list {
		s, err := fetch(ctx, dir, p)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p.Name, err))
			s, _ = load(dir, p)
			s.Err = clean(err.Error(), 500)
		}
		if err := save(reportFile(dir, p), s); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func save(file string, s Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".report-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), file)
}

type repo struct {
	ctx context.Context
	dir string
	key string
}

// git runs one command. It uses no configuration but the clone's own.
func (r repo) git(stdin string, args ...string) (string, error) {
	c := exec.CommandContext(r.ctx, "git", append([]string{"--git-dir=" + r.dir}, args...)...)
	c.WaitDelay = 5 * time.Second
	ssh := "ssh -F none -o BatchMode=yes -o StrictHostKeyChecking=yes -o ConnectTimeout=20"
	if r.key != "" {
		ssh += " -i " + r.key + " -o IdentitiesOnly=yes -o UserKnownHostsFile=" + filepath.Join(filepath.Dir(r.key), "known_hosts")
	}
	c.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Dir(r.dir), "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "GIT_ALLOW_PROTOCOL=ssh:https:file", "GIT_SSH_COMMAND=" + ssh}
	c.Stdin = strings.NewReader(stdin)
	var problem bytes.Buffer
	c.Stderr = &limited{&problem, 4 << 10}
	pipe, err := c.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := c.Start(); err != nil {
		return "", err
	}
	out, err := io.ReadAll(io.LimitReader(pipe, maxOut+1))
	if len(out) > maxOut {
		c.Process.Kill()
		c.Wait()
		return "", fmt.Errorf("git %s: the answer is too large", args[0])
	}
	if err = errors.Join(err, c.Wait()); err != nil {
		if r.ctx.Err() != nil {
			err = r.ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(problem.String()))
	}
	return string(out), nil
}

// limited drops what is over its limit.
type limited struct {
	b    *bytes.Buffer
	left int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.b.Write(p[:n])
	l.left -= n
	return len(p), nil
}

func fetch(ctx context.Context, dir string, p Project) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	r := repo{ctx, strings.TrimSuffix(reportFile(dir, p), ".json") + ".git", p.Key}
	s := Status{Name: p.Name}
	if _, err := os.Stat(filepath.Join(r.dir, "HEAD")); err != nil {
		if _, err := r.git("", "init", "--quiet", "--bare"); err != nil {
			return s, err
		}
	}
	if _, err := r.git("", "-c", "gc.autoDetach=false", "-c", "maintenance.autoDetach=false", "fetch", "--quiet", "--prune", "--no-tags", p.URL, "+refs/heads/*:refs/heads/*"); err != nil {
		return s, err
	}
	head := "refs/heads/" + p.Branch
	out, err := r.git("", "log", "-10", "--no-merges", "--format=%h%x00%ct%x00%s", head, "--")
	if err != nil {
		return s, err
	}
	s.Commits = commits(out)
	if out, err = r.git("", "for-each-ref", "--no-merged="+head, "--sort=-committerdate", "--count=30",
		"--format=%(refname:lstrip=2)%00%(committerdate:unix)%00%(subject)", "refs/heads"); err != nil {
		return s, err
	}
	s.Branches = commits(out)
	if err := r.tasks(head, p.Tasks, &s); err != nil {
		return s, err
	}
	files, err := r.files(head, p.Progress, maxNotes)
	if err != nil {
		return s, err
	}
	if len(files) == 1 {
		text, err := r.git("", "cat-file", "blob", files[0].hash)
		if err != nil {
			return s, err
		}
		s.Next = section(text, "Next")
	}
	s.Read = time.Now().UTC()
	return s, nil
}

func commits(out string) []Commit {
	var list []Commit
	for line := range strings.Lines(out) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\x00", 3)
		if len(f) != 3 {
			continue
		}
		sec, _ := strconv.ParseInt(f[1], 10, 64)
		list = append(list, Commit{clean(f[0], 120), time.Unix(sec, 0).UTC(), clean(f[2], 200)})
	}
	return list
}

type file struct{ hash, path string }

// files lists the ordinary files under a path that aren't over a size.
func (r repo) files(ref, path string, most int) ([]file, error) {
	out, err := r.git("", "ls-tree", "-r", "-l", "-z", ref, "--", path)
	if err != nil {
		return nil, err
	}
	var list []file
	for _, e := range strings.Split(out, "\x00") {
		info, name, _ := strings.Cut(e, "\t")
		f := strings.Fields(info) // mode, type, hash, size
		if len(f) != 4 || f[1] != "blob" || !strings.HasPrefix(f[0], "100") {
			continue
		}
		if size, err := strconv.Atoi(f[3]); err == nil && size <= most {
			list = append(list, file{f[2], name})
		}
	}
	return list, nil
}

func (r repo) tasks(ref, path string, s *Status) error {
	all, err := r.files(ref, path, maxFile)
	if err != nil {
		return err
	}
	var ask strings.Builder
	n := 0
	for _, f := range all {
		if strings.HasSuffix(f.path, ".md") {
			if n++; n > maxTasks {
				s.Warnings = append(s.Warnings, fmt.Sprintf("Only the first %d task files are read.", maxTasks))
				break
			}
			ask.WriteString(f.hash + "\n")
		}
	}
	if n == 0 {
		return nil
	}
	out, err := r.git(ask.String(), "cat-file", "--batch")
	if err != nil {
		return err
	}
	var texts []string
	for out != "" { // "<hash> blob <size>\n<text>\n"
		head, rest, _ := strings.Cut(out, "\n")
		f := strings.Fields(head)
		if len(f) != 3 {
			return errors.New("git cat-file: an answer that isn't understood")
		}
		size, err := strconv.Atoi(f[2])
		if err != nil || size < 0 || size >= len(rest) {
			return errors.New("git cat-file: an answer that isn't understood")
		}
		texts = append(texts, rest[:size])
		out = rest[size+1:]
	}
	s.count(texts)
	return nil
}
