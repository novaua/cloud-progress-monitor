// Package control creates, starts, stops, resizes and deletes machines. Every change is
// prepared first, shown to the user with its price, and then sent once. The
// one exception is AutoStop.
package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// API is what the control needs of oci.Client.
type API interface {
	Start(ctx context.Context, id, retryToken string) (oci.Instance, error)
	Stop(ctx context.Context, id, retryToken string) (oci.Instance, error)
	Resize(ctx context.Context, id string, ocpus, memoryGB int, retryToken string) (oci.Instance, error)
	Launch(ctx context.Context, l oci.Launch, retryToken string) (oci.Instance, error)
	Terminate(ctx context.Context, id string, keepBootVolume bool) error
	InitialCredentials(ctx context.Context, id string) (oci.Credentials, error)
	Subnets(ctx context.Context, compartment string) ([]oci.Subnet, error)
	AvailabilityDomains(ctx context.Context) ([]string, error)
	LatestImage(ctx context.Context, compartment, os, version, prefix, shape string) (id, name string, err error)
}

const (
	opTime      = 15 * time.Minute // a prepared change
	reserveTime = 15 * time.Minute // a sent change that the list doesn't show yet
	maxOps      = 50
	diskVPU     = 10 // "Balanced"
)

// Op is a prepared change. The page shows it, and Run sends exactly it.
type Op struct {
	Token  string // also Oracle's retry token
	Kind   string // start, stop, create, resize or delete
	Name   string
	Before float64 // USD per 24 h of all machines
	After  float64
	Create *Estimate
	Delete *Deletion
	Resize *Resizing

	made     time.Time
	id       string // all but create
	launch   oci.Launch
	adds     float64 // USD per 24 h
	auto     string  // why the program sends it by itself; empty: a person did
	finished bool
	result   Result
}

// Result is what became of an Op.
type Result struct {
	OK      bool
	Unknown bool // the answer was lost: running the same Op again is safe
	Text    string
}

type reservation struct {
	id     string // empty while the answer is missing
	perDay float64
	until  time.Time
}

type Control struct {
	api         API
	mon         *monitor.Monitor
	compartment string
	maxPerDay   float64
	self        func(context.Context) (string, error)
	logFile     string
	log         *slog.Logger
	now         func() time.Time

	acting sync.Mutex // one change at a time

	mu       sync.Mutex
	ops      map[string]*Op
	reserved map[string]reservation // by the Op's token
	sizes    map[string]size        // by the machine's ID

	auto       []AutoStop
	autoStates map[string]autoState // by the machine's name; guarded by mu, as kept
	kept       map[string]time.Time // by the machine's Key: stays on until then
	keepFile   string
	listOld    time.Duration
}

// New makes a Control. self returns the ID of the machine this program runs
// on, or "" when it isn't one of Oracle's.
func New(api API, mon *monitor.Monitor, compartment string, maxPerDay float64, self func(context.Context) (string, error), logFile string, log *slog.Logger) *Control {
	return &Control{api: api, mon: mon, compartment: compartment, maxPerDay: maxPerDay, self: self, logFile: logFile, log: log,
		now: time.Now, ops: map[string]*Op{}, reserved: map[string]reservation{}, sizes: map[string]size{}}
}

// MaxPerDay is the highest price per 24 h of all machines together.
func (c *Control) MaxPerDay() float64 { return c.maxPerDay }

// Key names a machine in the page without its ID.
func Key(id string) string {
	h := sha256.Sum256([]byte(id))
	return hex.EncodeToString(h[:8])
}

func (c *Control) machine(match func(monitor.Machine) bool) (m monitor.Machine, ok bool) {
	for _, m := range c.mon.Snapshot().Machines {
		if match(m) {
			return m, true
		}
	}
	return m, false
}

// committed is what all machines and drives cost per 24 h once the changes under way are
// done, leaving out one Op's own reservation.
func (c *Control) committed(except string) (float64, error) {
	s := c.mon.Snapshot()
	if s.Updated.IsZero() || s.Err != "" {
		return 0, errors.New("Oracle's list of machines can't be read now, so the cost limit can't be checked. Nothing was changed.")
	}
	if s.DrivesErr != "" {
		return 0, errors.New("Oracle's list of drives can't be read now, so the cost limit can't be checked. Nothing was changed.")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	perID, sum := map[string]float64{}, 0.0
	for token, r := range c.reserved {
		switch {
		case !c.now().Before(r.until):
			delete(c.reserved, token)
		case token == except:
		case r.id == "":
			sum += r.perDay
		default:
			perID[r.id] = max(perID[r.id], r.perDay)
		}
	}
	for _, m := range s.Machines {
		if m.State == "TERMINATED" || m.State == "TERMINATING" {
			delete(perID, m.ID)
			continue
		}
		reserved, has := perID[m.ID]
		delete(perID, m.ID)
		if !m.PriceKnown {
			if !has {
				return 0, fmt.Errorf("The price of %s isn't known, so the cost limit can't be checked. Nothing was changed.", m.Name)
			}
			sum += reserved
			continue
		}
		cost := m.RunPerDay
		if m.State == "STOPPED" || m.State == "STOPPING" {
			cost = m.StopPerDay
		}
		sum += max(cost, reserved)
	}
	for _, v := range perID { // made, but not listed yet
		sum += v
	}
	for _, d := range s.Drives {
		if !d.PriceKnown {
			return 0, fmt.Errorf("The price of the drive %s isn't known, so the cost limit can't be checked. Nothing was changed.", d.Name)
		}
		sum += d.PerDay
	}
	return sum, nil
}

func (c *Control) checkLimit(after float64) error {
	if after > c.maxPerDay+0.005 {
		return fmt.Errorf("That would cost $%.2f per 24 h for all machines and drives, over your limit of $%.2f. Nothing was changed.", after, c.maxPerDay)
	}
	return nil
}

func (c *Control) checkSelf(ctx context.Context, id string) error {
	self, err := c.self(ctx)
	if err != nil {
		return fmt.Errorf("It isn't known which machine this program runs on (%w), so no machine can be stopped or deleted from here.", err)
	}
	if self == id {
		return errors.New("This page runs on that machine: stopping or deleting it would cut you off. Use the Oracle console.")
	}
	return nil
}

func (c *Control) remember(op *Op) *Op {
	op.Token, op.made = rand.Text(), c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.ops) >= maxOps {
		oldest := ""
		for t, o := range c.ops {
			if oldest == "" || o.made.Before(c.ops[oldest].made) {
				oldest = t
			}
		}
		delete(c.ops, oldest)
	}
	c.ops[op.Token] = op
	return op
}

// Prepare checks a start or stop of the machine with this key.
func (c *Control) Prepare(ctx context.Context, kind, key string) (*Op, error) {
	if kind != "start" && kind != "stop" { // the others need more than a click
		return nil, errors.New("unknown action")
	}
	m, ok := c.machine(func(m monitor.Machine) bool { return Key(m.ID) == key })
	if !ok {
		return nil, errors.New("That machine isn't in the list any more.")
	}
	op := &Op{Kind: kind, Name: m.Name, id: m.ID}
	if err := c.allowed(ctx, op); err != nil {
		return nil, err
	}
	return c.remember(op), nil
}

// allowed checks an Op against the machines as they are now, and sets its
// costs.
func (c *Control) allowed(ctx context.Context, op *Op) error {
	if op.Kind == "create" {
		if _, exists := c.machine(func(m monitor.Machine) bool {
			return strings.EqualFold(m.Name, op.Name) && m.State != "TERMINATED"
		}); exists {
			return fmt.Errorf("There is a machine named %s already.", op.Name)
		}
		return c.price(op)
	}
	m, ok := c.machine(func(m monitor.Machine) bool { return m.ID == op.id })
	if !ok {
		return errors.New("That machine isn't in the list any more.")
	}
	switch op.Kind {
	case "start":
		if m.State != "STOPPED" {
			return fmt.Errorf("%s can't be started: it is %s.", m.Name, m.State)
		}
		if err := c.settled(m); err != nil {
			return err
		}
		if !m.PriceKnown {
			return fmt.Errorf("The price of %s isn't known, so the cost limit can't be checked. Nothing was changed.", m.Name)
		}
		op.adds = m.RunPerDay - m.StopPerDay
		return c.price(op)
	case "stop":
		if err := c.checkSelf(ctx, m.ID); err != nil {
			return err
		}
		if m.State != "RUNNING" {
			return fmt.Errorf("%s can't be stopped: it is %s.", m.Name, m.State)
		}
		// Stopping saves money: it never waits for a price.
		if before, err := c.committed(op.Token); err == nil {
			op.Before, op.After = before, before
			if m.PriceKnown {
				op.After -= m.RunPerDay - m.StopPerDay
			}
		}
		return nil
	case "delete":
		return c.deletable(ctx, op, m)
	case "resize":
		return c.resizable(op, m)
	}
	return errors.New("unknown action")
}

func (c *Control) price(op *Op) (err error) {
	if op.Before, err = c.committed(op.Token); err != nil {
		return err
	}
	op.After = op.Before + op.adds
	return c.checkLimit(op.After)
}

// Run sends a prepared change. Running one again returns the first result, or
// repeats the request with the same retry token when the answer was lost.
func (c *Control) Run(ctx context.Context, token string) (Op, Result) {
	c.acting.Lock()
	defer c.acting.Unlock()
	c.mu.Lock()
	op := c.ops[token]
	c.mu.Unlock()
	// Oracle forgets a retry token after 24 hours.
	if op == nil || !op.finished && (c.now().Sub(op.made) > 12*time.Hour || !op.result.Unknown && c.now().Sub(op.made) > opTime) {
		return Op{}, Result{Text: "This question is too old. Go back and ask for the change again."}
	}
	if op.finished {
		return *op, op.result
	}
	if !op.result.Unknown { // a repeat was allowed the first time
		before := c.now()
		c.mon.Poll(ctx)
		if op.auto != "" {
			if err := c.stillDue(op, before); err != nil {
				return *op, c.finish(op, Result{Text: err.Error()})
			}
		}
		if err := c.allowed(ctx, op); err != nil {
			return *op, c.finish(op, Result{Text: err.Error()})
		}
	}
	if op.Kind == "start" || op.Kind == "create" {
		full := op.adds
		if m, ok := c.machine(func(m monitor.Machine) bool { return m.ID == op.id && op.id != "" }); ok {
			full = m.RunPerDay
		}
		c.reserve(op.Token, reservation{id: op.id, perDay: full, until: c.now().Add(reserveTime)})
	}
	if op.Kind == "resize" {
		c.expectSize(op)
	}
	c.record(op, "sending", op.auto)
	var inst oci.Instance
	var err error
	switch op.Kind {
	case "start":
		inst, err = c.api.Start(ctx, op.id, op.Token)
	case "stop":
		inst, err = c.api.Stop(ctx, op.id, op.Token)
	case "create":
		inst, err = c.api.Launch(ctx, op.launch, op.Token)
	case "delete":
		err = c.terminate(ctx, op)
	case "resize":
		inst, err = c.api.Resize(ctx, op.id, op.Resize.OCPUs, op.Resize.MemoryGB, op.Token)
	}
	var refused *oci.APIError
	switch {
	case err == nil:
		if op.Kind == "stop" || op.Kind == "delete" {
			c.release(op.id)
		}
		if op.Kind == "create" {
			op.id = inst.ID
			c.reserve(op.Token, reservation{id: inst.ID, perDay: op.adds, until: c.now().Add(reserveTime)})
		}
		if op.Kind == "delete" {
			c.finish(op, Result{OK: true, Text: op.deleted()})
			break
		}
		c.finish(op, Result{OK: true, Text: map[string]string{
			"start":  "Oracle is starting " + op.Name + ".",
			"stop":   op.Name + " is shutting down. If it takes more than 15 minutes, Oracle cuts the power.",
			"create": "Oracle is creating " + op.Name + ".",
			"resize": "Oracle is resizing " + op.Name + ". It stays stopped: start it when you need it.",
		}[op.Kind]})
	case errors.As(err, &refused) && refused.Status >= 300 && refused.Status < 500 && refused.Status != http.StatusTooManyRequests && refused.Status != http.StatusRequestTimeout:
		c.reserve(op.Token, reservation{})
		if op.Kind == "resize" {
			c.forgetSize(op.id)
		}
		c.finish(op, Result{Text: "Oracle refused it: " + refused.Code + ": " + refused.Message})
	default:
		op.result = Result{Unknown: true, Text: "There was no clear answer (" + err.Error() + "). The change may have been made. Trying again is safe: it can't happen twice."}
		c.record(op, "no answer", err.Error())
	}
	c.mon.Poll(ctx)
	return *op, op.result
}

func (c *Control) reserve(token string, r reservation) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if r.until.IsZero() {
		delete(c.reserved, token)
	} else {
		c.reserved[token] = r
	}
}

// release drops what is reserved for a machine: it was started, and is being
// stopped now.
func (c *Control) release(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for t, r := range c.reserved {
		if r.id == id {
			delete(c.reserved, t)
		}
	}
}

func (c *Control) finish(op *Op, r Result) Result {
	op.finished, op.result = true, r
	if r.OK {
		detail := ""
		if op.Delete != nil {
			detail = "with its disk"
			if op.Delete.KeepDisk {
				detail = "disk kept"
			}
		}
		if op.auto != "" {
			detail = op.auto
		}
		if op.Resize != nil {
			detail = op.Resize.String()
		}
		c.record(op, "done", detail)
	} else {
		c.record(op, "refused", r.Text)
	}
	return r
}

// Entry is one line of the action log.
type Entry struct {
	Time   time.Time `json:"time"`
	Action string    `json:"action"`
	Name   string    `json:"machine"`
	Result string    `json:"result"`
	Detail string    `json:"detail,omitempty"`
}

func (c *Control) record(op *Op, result, detail string) {
	c.log.Info("action", "action", op.Kind, "machine", op.Name, "result", result, "detail", detail)
	line, err := json.Marshal(Entry{c.now().UTC(), op.Kind, op.Name, result, detail})
	if err == nil {
		var f *os.File
		if f, err = os.OpenFile(c.logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, err = f.Write(append(line, '\n'))
			err = errors.Join(err, f.Close())
		}
	}
	if err != nil {
		c.log.Error("the action log can't be written", "err", err)
	}
}

// Recent returns the newest entries of the action log, newest first.
func (c *Control) Recent(n int) []Entry {
	f, err := os.Open(c.logFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 64<<10 {
		f.Seek(-64<<10, io.SeekEnd)
	}
	data, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	var out []Entry
	for _, line := range slices.Backward(strings.Split(string(data), "\n")) {
		var e Entry
		if len(out) < n && json.Unmarshal([]byte(line), &e) == nil {
			out = append(out, e)
		}
	}
	return out
}

// System is an image on offer; the newest one is used.
type System struct {
	Label, OS, Version, Prefix string
}

// Shape is a shape on offer.
type Shape struct {
	Name, Label string
	MaxOCPU     int
}

var Systems = []System{
	{"Windows Server 2025 Standard", "Windows", "Server 2025 Standard", "Windows-Server-2025-Standard-Edition-VM-20"},
	{"Windows Server 2022 Standard", "Windows", "Server 2022 Standard", "Windows-Server-2022-Standard-Edition-VM-20"},
}

var Shapes = []Shape{
	{"VM.Standard.E5.Flex", "E5 (newer, faster)", 94},
	{"VM.Standard.E4.Flex", "E4 (cheaper)", 64},
}

// Form is the create form as typed.
type Form struct {
	Name, System, Shape, OCPUs, MemoryGB, DiskGB, Subnet, Domain string
	PublicIP                                                     bool
}

// Presets fill the form.
var Presets = []struct {
	Key, Label string
	Form       Form
}{
	{"dev", "Development PC", Form{Name: "dev-pc", System: Systems[0].Label, Shape: Shapes[0].Name, OCPUs: "2", MemoryGB: "16", DiskGB: "256"}},
	{"agent", "Small agent PC", Form{Name: "agent-1", System: Systems[1].Label, Shape: Shapes[1].Name, OCPUs: "1", MemoryGB: "8", DiskGB: "100"}},
}

// Choices are the networks and places on offer.
type Choices struct {
	Subnets []Choice
	Domains []string
}

type Choice struct{ Key, Label string }

func (c *Control) Choices(ctx context.Context) (Choices, error) {
	subnets, domains, err := c.places(ctx)
	ch := Choices{Domains: domains}
	for _, s := range subnets {
		kind := "public"
		if s.Private {
			kind = "private"
		}
		ch.Subnets = append(ch.Subnets, Choice{Key(s.ID), s.Name + " (" + kind + ", " + s.CIDR + ")"})
	}
	return ch, err
}

func (c *Control) places(ctx context.Context) ([]oci.Subnet, []string, error) {
	subnets, err := c.api.Subnets(ctx, c.compartment)
	if err != nil {
		return nil, nil, err
	}
	subnets = slices.DeleteFunc(subnets, func(s oci.Subnet) bool { return s.State != "AVAILABLE" })
	domains, err := c.api.AvailabilityDomains(ctx)
	return subnets, domains, err
}

// Estimate is the price of a new machine and what it is made from.
type Estimate struct {
	System, Image, Shape, Subnet           string
	OCPUs, MemoryGB, DiskGB                int
	PublicIP                               bool
	Running, EightHours, Stopped, PerMonth float64 // per 24 h; a month of 30 days running
}

// Windows computer names have at most 15 characters.
var machineName = regexp.MustCompile(`^[A-Za-z]([A-Za-z0-9-]{0,13}[A-Za-z0-9])?$`)

const maxMemory = 1024 // GB

var errMemory = errors.New("Memory must be from 1 to 64 GB per OCPU.")

func memoryFits(ocpus, memoryGB int) bool { return memoryGB >= ocpus && memoryGB <= 64*ocpus }

func whole(what, s string, low, high int) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < low || n > high {
		return 0, fmt.Errorf("%s must be a whole number from %d to %d.", what, low, high)
	}
	return n, nil
}

// PrepareCreate checks the form. The errors are for the person who typed it.
func (c *Control) PrepareCreate(ctx context.Context, f Form) (*Op, []string) {
	var bad []string
	fail := func(format string, a ...any) { bad = append(bad, fmt.Sprintf(format, a...)) }
	if !machineName.MatchString(f.Name) {
		fail("The name needs 1 to 15 letters, digits or hyphens, starting with a letter.")
	}
	sys := slices.IndexFunc(Systems, func(s System) bool { return s.Label == f.System })
	if sys < 0 {
		fail("Choose a system.")
	}
	number := func(what, s string, low, high int) int {
		n, err := whole(what, s, low, high)
		if err != nil {
			bad = append(bad, err.Error())
		}
		return n
	}
	ocpus, shape := 0, slices.IndexFunc(Shapes, func(s Shape) bool { return s.Name == f.Shape })
	if shape < 0 {
		fail("Choose a processor type.")
	} else {
		ocpus = number("OCPUs", f.OCPUs, 1, Shapes[shape].MaxOCPU)
	}
	memory := number("Memory", f.MemoryGB, 1, maxMemory)
	disk := number("Disk", f.DiskGB, 50, 32768)
	if len(bad) == 0 && !memoryFits(ocpus, memory) {
		bad = append(bad, errMemory.Error())
	}
	if len(bad) > 0 {
		return nil, bad
	}
	subnets, domains, err := c.places(ctx)
	if err != nil {
		return nil, []string{err.Error()}
	}
	net := slices.IndexFunc(subnets, func(s oci.Subnet) bool { return Key(s.ID) == f.Subnet })
	if net < 0 {
		return nil, []string{"Choose a network."}
	}
	subnet := subnets[net]
	if !slices.Contains(domains, f.Domain) {
		return nil, []string{"Choose a place (availability domain)."}
	}
	if subnet.AvailabilityDomain != "" && subnet.AvailabilityDomain != f.Domain {
		return nil, []string{"That network belongs to another availability domain."}
	}
	if f.PublicIP && subnet.Private {
		return nil, []string{"A private network can't have public addresses."}
	}
	s := Systems[sys]
	imageID, image, err := c.api.LatestImage(ctx, c.compartment, s.OS, s.Version, s.Prefix, f.Shape)
	if err != nil {
		return nil, []string{err.Error()}
	}
	run, stopped, known := c.mon.Prices().PerDay(f.Shape, s.OS, ocpus, memory, disk, diskVPU)
	if !known {
		return nil, []string{"The price of this processor type isn't known: add it to prices in the config."}
	}
	op := &Op{Kind: "create", Name: f.Name, adds: run, Create: &Estimate{System: s.Label, Image: image, Shape: f.Shape, Subnet: subnet.Name,
		OCPUs: ocpus, MemoryGB: memory, DiskGB: disk, PublicIP: f.PublicIP,
		Running: run, EightHours: stopped + (run-stopped)/3, Stopped: stopped, PerMonth: run * 30}}
	l := &op.launch
	l.Compartment, l.AvailabilityDomain, l.Name, l.Shape = c.compartment, f.Domain, f.Name, f.Shape
	l.ShapeConfig.OCPUs, l.ShapeConfig.MemoryGB = ocpus, memory
	l.Source.Type, l.Source.ImageID, l.Source.DiskGB, l.Source.VPUPerGB = "image", imageID, disk, diskVPU
	l.VNIC.SubnetID, l.VNIC.PublicIP = subnet.ID, f.PublicIP
	l.Tags = map[string]string{"created-by": "cloudmon"}
	if err := c.allowed(ctx, op); err != nil {
		return nil, []string{err.Error()}
	}
	return c.remember(op), nil
}
