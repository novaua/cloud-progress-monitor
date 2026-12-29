// cloudmon is a small control panel for the machines of an Oracle Cloud
// account, on a local web page.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci"
	"github.com/novaua/cloud-progress-monitor/internal/projects"
	"github.com/novaua/cloud-progress-monitor/internal/web"
)

const usage = `cloudmon shows, creates, starts, stops and deletes the machines of an Oracle Cloud account
on a local web page.

Usage:
  cloudmon serve [-config <file>]         run until Ctrl+C or SIGTERM
  cloudmon fetch [-config <file>]         read the projects from their Git repositories once
  cloudmon set-password [-config <file>]  set the page's password (asked for, or one line on stdin)

The config file defaults to /etc/cloudmon/config.json.
`

type config struct {
	Listen       string             `json:"listen"`
	OCIConfig    string             `json:"ociConfig"`
	OCIProfile   string             `json:"ociProfile"`
	Compartments []string           `json:"compartments"`
	PollSeconds  int                `json:"pollSeconds"`
	StateFile    string             `json:"stateFile"`
	PasswordFile string             `json:"passwordFile"`
	ActionLog    string             `json:"actionLog"`
	MaxPerDay    float64            `json:"maxPerDay"`
	Budget       *monitor.Budget    `json:"budget"`
	AutoStop     []control.AutoStop `json:"autoStop"`
	FreeMachines []string           `json:"freeMachines"`
	ThisInstance string             `json:"thisInstance"`
	SSHHost      string             `json:"sshHost"`
	NewsFile     string             `json:"newsFile"`
	RunsFile     string             `json:"runsFile"`
	Prices       *monitor.Prices    `json:"prices"`

	Projects    []projects.Project `json:"projects"`
	ProjectsDir string             `json:"projectsDir"` // clones and reports
}

// The page shows it inside a command to copy.
var sshHost = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*$`)

func loadConfig(file string) (*config, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	prices := monitor.DefaultPrices()
	c := &config{Listen: "127.0.0.1:8780", PollSeconds: 60, ActionLog: "actions.jsonl", MaxPerDay: 20, Prices: &prices}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("%s: text after the settings", file)
	}
	if c.Prices == nil {
		c.Prices = &prices
	}
	a, err := netip.ParseAddrPort(c.Listen)
	if err != nil || !a.Addr().IsLoopback() {
		return nil, fmt.Errorf("%s: listen must be a loopback address with a port, such as 127.0.0.1:8780", file)
	}
	if c.PollSeconds < 15 || c.PollSeconds > 3600 {
		return nil, fmt.Errorf("%s: pollSeconds must be from 15 to 3600", file)
	}
	if c.SSHHost != "" && !sshHost.MatchString(c.SSHHost) {
		return nil, fmt.Errorf("%s: sshHost must look like user@server", file)
	}
	if c.MaxPerDay < 0 {
		return nil, fmt.Errorf("%s: maxPerDay must not be negative", file)
	}
	if c.Budget != nil {
		if err := c.Budget.Check(); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
	}
	if slices.Contains(c.FreeMachines, "") {
		return nil, fmt.Errorf("%s: freeMachines has an empty name", file)
	}
	if err := control.ValidAutoStop(c.AutoStop); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	for i, a := range c.AutoStop {
		if !filepath.IsAbs(a.Activity) {
			c.AutoStop[i].Activity = filepath.Join(filepath.Dir(file), a.Activity)
		}
	}
	for _, p := range []struct {
		name  string
		value *string
	}{{"ociConfig", &c.OCIConfig}, {"stateFile", &c.StateFile}, {"passwordFile", &c.PasswordFile}, {"actionLog", &c.ActionLog}} {
		if *p.value == "" {
			return nil, fmt.Errorf("%s: %s is missing", file, p.name)
		}
		if !filepath.IsAbs(*p.value) { // relative to the config file
			*p.value = filepath.Join(filepath.Dir(file), *p.value)
		}
	}
	for _, p := range []*string{&c.NewsFile, &c.RunsFile} {
		if *p != "" && !filepath.IsAbs(*p) {
			*p = filepath.Join(filepath.Dir(file), *p)
		}
	}
	if c.ProjectsDir == "" {
		c.ProjectsDir = filepath.Join(filepath.Dir(c.StateFile), "projects")
	} else if !filepath.IsAbs(c.ProjectsDir) {
		c.ProjectsDir = filepath.Join(filepath.Dir(file), c.ProjectsDir)
	}
	if err := projects.Check(c.Projects, filepath.Dir(file)); err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return c, nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "cloudmon:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return errors.New("no command")
	}
	fs := flag.NewFlagSet(args[0], flag.ExitOnError)
	file := fs.String("config", "/etc/cloudmon/config.json", "the config file")
	var do func(*config) error
	switch args[0] {
	case "serve":
		do = serve
	case "fetch":
		do = fetch
	case "set-password":
		do = setPassword
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	default:
		return fmt.Errorf("unknown command %q; try cloudmon help", args[0])
	}
	fs.Parse(args[1:])
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected %q", fs.Arg(0))
	}
	c, err := loadConfig(*file)
	if err != nil {
		return err
	}
	return do(c)
}

func serve(c *config) error {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	hash, err := os.ReadFile(c.PasswordFile)
	if err != nil {
		return fmt.Errorf("%w (run cloudmon set-password first)", err)
	}
	oc, err := oci.LoadConfig(c.OCIConfig, c.OCIProfile)
	if err != nil {
		return err
	}
	if len(c.Compartments) == 0 {
		c.Compartments = []string{oc.Tenancy}
	}
	client := oci.NewClient(oc)
	m, err := monitor.New(client, c.Compartments, *c.Prices, c.StateFile, log)
	if err != nil {
		return err
	}
	m.Probe, m.Free = monitor.ProbeDesktop, c.FreeMachines
	every := time.Duration(c.PollSeconds) * time.Second
	ctl := control.New(client, m, c.Compartments[0], c.MaxPerDay, control.Self(c.ThisInstance), c.ActionLog, log)
	if err := ctl.SetAutoStop(c.AutoStop, filepath.Join(filepath.Dir(c.StateFile), "keep.json"), every); err != nil {
		return err
	}
	watched := func() []projects.Status { return projects.Read(c.ProjectsDir, c.Projects) }
	h, err := web.New(string(hash), c.SSHHost, c.NewsFile, c.RunsFile, c.Budget, m.Snapshot, watched, ctl, 3*every, log)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", c.Listen)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	polled := make(chan struct{})
	go func() { defer close(polled); m.Run(ctx, every) }()
	stopping := make(chan struct{})
	go func() { defer close(stopping); ctl.RunAutoStop(ctx) }()
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second,
		WriteTimeout: 2 * time.Minute, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	log.Info("running", "url", "http://"+ln.Addr().String()+"/")
	select {
	case err = <-served:
		stop()
	case <-ctx.Done():
		// Long enough for a change that is being sent.
		end, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		err = srv.Shutdown(end)
	}
	<-polled
	<-stopping
	log.Info("stopped")
	return err
}

func fetch(c *config) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return projects.Fetch(ctx, c.ProjectsDir, c.Projects)
}

func setPassword(c *config) error {
	in := bufio.NewReader(os.Stdin)
	fi, err := os.Stdin.Stat()
	if err != nil {
		return err
	}
	ask := func(prompt string) (string, error) {
		fmt.Fprint(os.Stderr, prompt)
		s, err := in.ReadString('\n')
		fmt.Fprintln(os.Stderr)
		if err != nil && (err != io.EOF || s == "") {
			return "", err
		}
		return strings.TrimRight(s, "\r\n"), nil
	}
	var password string
	if fi.Mode()&os.ModeCharDevice == 0 {
		if password, err = ask(""); err != nil {
			return err
		}
	} else {
		if err := stty("-echo"); err != nil {
			return fmt.Errorf("the terminal can't hide the password: %w", err)
		}
		defer stty("echo")
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		go func() { <-sig; stty("echo"); os.Exit(1) }()
		if password, err = ask(fmt.Sprintf("New password (at least %d characters): ", web.MinPassword)); err != nil {
			return err
		}
		again, err := ask("Again: ")
		if err != nil {
			return err
		}
		if again != password {
			return errors.New("the passwords differ; nothing was changed")
		}
	}
	hash, err := web.HashPassword(password)
	if err != nil {
		return err
	}
	if err := os.WriteFile(c.PasswordFile, []byte(hash+"\n"), 0o600); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "The password is set. Restart cloudmon if it runs.")
	return nil
}

func stty(arg string) error {
	cmd := exec.Command("stty", arg)
	cmd.Stdin = os.Stdin
	return cmd.Run()
}
