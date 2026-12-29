// Package ocitest simulates the part of Oracle's API that this program uses.
package ocitest

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

var key = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

// Server is a simulated account.
type Server struct {
	t      testing.TB
	Client *oci.Client

	mu        sync.Mutex
	instances []oci.Instance
	disks     map[string]oci.BootVolume
	kept      map[string]bool // machines deleted without their boot disk
	drives    []oci.Volume
	attached  map[string]string       // drive to machine, by ID
	done      map[string]oci.Instance // by retry token
	changes   []string                // made, not asked for
	launched  []oci.Launch
	sizes     map[string][2]float64 // new ones that the list doesn't show yet

	Refuse     int  // answer changes with this status
	LoseAnswer bool // make the next change, but cut the connection
	Hide       bool // new machines aren't listed yet
	HideSize   bool // new sizes aren't listed yet
	ListFails  bool
	NoDrives   bool // the drives can't be read
	NoPassword bool // the initial password isn't there yet
}

func New(t testing.TB) *Server {
	s := &Server{t: t, disks: map[string]oci.BootVolume{}, kept: map[string]bool{}, attached: map[string]string{}, done: map[string]oci.Instance{}, sizes: map[string][2]float64{}}
	h := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(h.Close)
	s.Client = oci.NewClient(&oci.Config{User: "u", Tenancy: "root", Fingerprint: "f", Region: "xx-test-1", Key: key()})
	s.Client.SetBase(h.URL)
	return s
}

// The first login of every machine.
const User, Password = "opc", `Sim<b>&"1`

// Set changes the simulator's switches.
func (s *Server) Set(f func(*Server)) { s.mu.Lock(); defer s.mu.Unlock(); f(s) }

// Add puts a Windows machine into the account.
func (s *Server) Add(name, state string, ocpus, memory, disk int) (id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.add(name, state, "VM.Standard.E5.Flex", ocpus, memory, disk).ID
}

func (s *Server) add(name, state, shape string, ocpus, memory, disk int) oci.Instance {
	i := oci.Instance{ID: fmt.Sprintf("id-%d-%s", len(s.instances), name), Name: name, State: state, Shape: shape, AvailabilityDomain: "AD-1"}
	i.ShapeConfig.OCPUs, i.ShapeConfig.MemoryGB, i.Source.ImageID = float64(ocpus), float64(memory), "windows"
	s.instances = append(s.instances, i)
	s.disks[i.ID] = oci.BootVolume{SizeGB: float64(disk), VPUPerGB: 10}
	return i
}

// AddDrive puts a data drive into the account, attached to a machine or, with
// "", to nothing.
func (s *Server) AddDrive(name, machine string, sizeGB int, created time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := oci.Volume{ID: "drive-" + name, Name: name, State: "AVAILABLE", Created: created, SizeGB: float64(sizeGB), VPUPerGB: 10}
	s.drives = append(s.drives, d)
	for _, i := range s.instances {
		if i.Name == machine {
			s.attached[d.ID] = i.ID
		}
	}
}

// SetState changes a machine's state.
func (s *Server) SetState(name, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.instances {
		if s.instances[n].Name == name {
			s.instances[n].State = state
		}
	}
}

// Rename changes a machine's name.
func (s *Server) Rename(from, to string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for n := range s.instances {
		if s.instances[n].Name == from {
			s.instances[n].Name = to
		}
	}
}

// Changes are the changes made so far, such as "START dev-pc".
func (s *Server) Changes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.changes...)
}

// Launched are the details of the machines created.
func (s *Server) Launched() []oci.Launch {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]oci.Launch(nil), s.launched...)
}

var auth = regexp.MustCompile(`headers="([^"]+)",signature="([^"]+)"$`)

func (s *Server) signed(r *http.Request, body []byte) bool {
	want := "date (request-target) host"
	if r.Method == "POST" || r.Method == "PUT" {
		want += " x-content-sha256 content-type content-length"
		h := sha256.Sum256(body)
		if r.Header.Get("X-Content-Sha256") != base64.StdEncoding.EncodeToString(h[:]) || r.Header.Get("Content-Length") == "" {
			return false
		}
	}
	m := auth.FindStringSubmatch(r.Header.Get("Authorization"))
	if m == nil || m[1] != want {
		return false
	}
	var lines []string
	for _, h := range strings.Fields(m[1]) {
		v := r.Header.Get(h)
		switch h {
		case "(request-target)":
			v = strings.ToLower(r.Method) + " " + r.RequestURI
		case "host":
			v = r.Host
		}
		lines = append(lines, h+": "+v)
	}
	sig, _ := base64.StdEncoding.DecodeString(m[2])
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return rsa.VerifyPKCS1v15(&key().PublicKey, crypto.SHA256, sum[:], sig) == nil
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	answer := func(status int, v any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	type problem struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if !s.signed(r, body) {
		s.t.Errorf("%s %s: bad signature", r.Method, r.URL.Path)
		answer(401, problem{"NotAuthenticated", "bad signature"})
		return
	}
	id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if r.Method == "POST" {
		token := r.Header.Get("Opc-Retry-Token")
		if token == "" {
			s.t.Error("a change without a retry token")
		}
		if s.Refuse != 0 {
			answer(s.Refuse, problem{"LimitExceeded", "no room"})
			return
		}
		inst, repeated := s.done[token]
		if !repeated {
			if r.URL.Path == "/instances" {
				var l oci.Launch
				if err := json.Unmarshal(body, &l); err != nil {
					s.t.Error(err)
				}
				s.launched = append(s.launched, l)
				inst = s.add(l.Name, "PROVISIONING", l.Shape, l.ShapeConfig.OCPUs, l.ShapeConfig.MemoryGB, l.Source.DiskGB)
				s.changes = append(s.changes, "CREATE "+l.Name)
			} else {
				action := r.URL.Query().Get("action")
				for n := range s.instances {
					if s.instances[n].ID == id {
						s.instances[n].State = map[string]string{"START": "STARTING", "SOFTSTOP": "STOPPING"}[action]
						inst = s.instances[n]
					}
				}
				if inst.ID == "" {
					answer(404, problem{"NotAuthorizedOrNotFound", "no such instance"})
					return
				}
				s.changes = append(s.changes, action+" "+inst.Name)
			}
			s.done[token] = inst
		}
		if s.LoseAnswer {
			s.LoseAnswer = false
			panic(http.ErrAbortHandler)
		}
		answer(200, inst)
		return
	}
	if r.Method == "PUT" {
		var d struct {
			ShapeConfig struct {
				OCPUs    float64 `json:"ocpus"`
				MemoryGB float64 `json:"memoryInGBs"`
			} `json:"shapeConfig"`
			Constraint string `json:"updateOperationConstraint"`
		}
		token := r.Header.Get("Opc-Retry-Token")
		if err := json.Unmarshal(body, &d); err != nil || token == "" || d.Constraint != "AVOID_DOWNTIME" || d.ShapeConfig.OCPUs < 1 {
			s.t.Errorf("a wrong update: %s, retry token %q", body, token)
		}
		if s.Refuse != 0 {
			answer(s.Refuse, problem{"LimitExceeded", "no room"})
			return
		}
		inst, repeated := s.done[token]
		for n := range s.instances {
			i := &s.instances[n]
			if repeated || i.ID != id || r.URL.Path != "/instances/"+id {
				continue
			}
			if i.State != "STOPPED" {
				answer(409, problem{"IncorrectState", "it needs a restart"})
				return
			}
			s.sizes[id] = [2]float64{d.ShapeConfig.OCPUs, d.ShapeConfig.MemoryGB}
			inst = *i
			inst.ShapeConfig = d.ShapeConfig
			s.done[token] = inst
			s.changes = append(s.changes, fmt.Sprintf("RESIZE %s to %g OCPU, %g GB", i.Name, d.ShapeConfig.OCPUs, d.ShapeConfig.MemoryGB))
		}
		if inst.ID == "" {
			answer(404, problem{"NotAuthorizedOrNotFound", "no such instance"})
			return
		}
		if s.LoseAnswer {
			s.LoseAnswer = false
			panic(http.ErrAbortHandler)
		}
		answer(200, inst)
		return
	}
	if r.Method == "DELETE" {
		q := r.URL.Query()
		if q.Get("preserveDataVolumesCreatedAtLaunch") != "true" {
			s.t.Error("data volumes aren't kept")
		}
		how, ok := map[string]string{"true": ", disk kept", "false": " with its disk"}[q.Get("preserveBootVolume")]
		if !ok {
			s.t.Error("a delete that doesn't say what happens to the disk")
		}
		if s.Refuse != 0 {
			answer(s.Refuse, problem{"IncorrectState", "not now"})
			return
		}
		for n := range s.instances {
			i := &s.instances[n]
			if i.ID != id || r.URL.Path != "/instances/"+id {
				continue
			}
			if i.State == "TERMINATING" || i.State == "TERMINATED" {
				answer(409, problem{"IncorrectState", "it is " + i.State})
				return
			}
			i.State = "TERMINATING"
			s.kept[i.ID] = q.Get("preserveBootVolume") == "true"
			s.changes = append(s.changes, "DELETE "+i.Name+how)
			if s.LoseAnswer {
				s.LoseAnswer = false
				panic(http.ErrAbortHandler)
			}
			w.WriteHeader(204)
			return
		}
		answer(404, problem{"NotAuthorizedOrNotFound", "no such instance"})
		return
	}
	switch {
	case r.URL.Path == "/instances":
		if s.ListFails {
			answer(500, problem{"InternalError", "try later"})
			return
		}
		out := []oci.Instance{}
		for n := range s.instances {
			i := &s.instances[n]
			if z, ok := s.sizes[i.ID]; ok && !s.HideSize {
				i.ShapeConfig.OCPUs, i.ShapeConfig.MemoryGB = z[0], z[1]
				delete(s.sizes, i.ID)
			}
		}
		for _, i := range s.instances {
			if !s.Hide || i.State != "PROVISIONING" {
				out = append(out, i)
			}
		}
		answer(200, out)
	case r.URL.Path == "/vnicAttachments":
		out := []oci.VNICAttachment{}
		for _, i := range s.instances {
			if i.State != "PROVISIONING" {
				out = append(out, oci.VNICAttachment{InstanceID: i.ID, VNICID: i.ID, State: "ATTACHED"})
			}
		}
		answer(200, out)
	case strings.HasPrefix(r.URL.Path, "/vnics/"):
		for n, i := range s.instances {
			if i.ID == id {
				answer(200, oci.VNIC{PrivateIP: fmt.Sprintf("10.0.1.%d", 10+n), Primary: true})
				return
			}
		}
		answer(404, problem{"NotAuthorizedOrNotFound", "no such VNIC"})
	case strings.HasPrefix(r.URL.Path, "/instances/") && id == "initialCredentials":
		if s.NoPassword {
			answer(404, problem{"NotAuthorizedOrNotFound", "no credentials"})
			return
		}
		answer(200, oci.Credentials{User: User, Password: Password})
	case r.URL.Path == "/bootVolumeAttachments":
		out := []oci.BootVolumeAttachment{}
		for _, i := range s.instances {
			if i.State != "PROVISIONING" && i.State != "TERMINATED" { // comes later, as at Oracle
				out = append(out, oci.BootVolumeAttachment{InstanceID: i.ID, BootVolumeID: "boot-" + i.ID, State: "ATTACHED"})
			}
		}
		answer(200, out)
	case s.NoDrives && (r.URL.Path == "/volumes" || r.URL.Path == "/bootVolumes" || r.URL.Path == "/volumeAttachments"):
		answer(404, problem{"NotAuthorizedOrNotFound", "no right to read volumes"})
	case r.URL.Path == "/volumes":
		answer(200, append([]oci.Volume{}, s.drives...))
	case r.URL.Path == "/volumeAttachments":
		out := []oci.VolumeAttachment{}
		for _, d := range s.drives {
			if to := s.attached[d.ID]; to != "" {
				out = append(out, oci.VolumeAttachment{InstanceID: to, VolumeID: d.ID, State: "ATTACHED"})
			}
		}
		answer(200, out)
	case r.URL.Path == "/bootVolumes":
		out := []oci.Volume{}
		for _, i := range s.instances {
			d := oci.Volume{ID: "boot-" + i.ID, Name: i.Name + " (Boot Volume)", State: "AVAILABLE", SizeGB: s.disks[i.ID].SizeGB, VPUPerGB: 10}
			if i.State == "PROVISIONING" { // its machine isn't listed with it yet
				d.Created = time.Now()
			}
			if i.State == "TERMINATED" && !s.kept[i.ID] {
				d.State = "TERMINATED"
			}
			out = append(out, d)
		}
		answer(200, out)
	case strings.HasPrefix(r.URL.Path, "/bootVolumes/"):
		answer(200, s.disks[strings.TrimPrefix(id, "boot-")])
	case strings.HasPrefix(r.URL.Path, "/images/"):
		answer(200, oci.Image{OS: "Windows", OSVersion: "Server"})
	case r.URL.Path == "/images":
		type image struct {
			ID    string `json:"id"`
			Name  string `json:"displayName"`
			State string `json:"lifecycleState"`
		}
		base := "Windows-" + strings.Replace(strings.Replace(r.URL.Query().Get("operatingSystemVersion"), " ", "-", -1), "Standard", "Standard-Edition-VM-", 1)
		answer(200, []image{{"pv", base + "PV-2026.12.01-0", "AVAILABLE"}, {"newest", base + "2026.11.14-3", "AVAILABLE"}, {"older", base + "2026.10.14-0", "AVAILABLE"}})
	case r.URL.Path == "/subnets":
		answer(200, []oci.Subnet{{ID: "sub-pub", Name: "public", CIDR: "10.0.0.0/24", State: "AVAILABLE"},
			{ID: "sub-priv", Name: "private", CIDR: "10.0.1.0/24", State: "AVAILABLE", Private: true}, {ID: "sub-old", Name: "gone", State: "TERMINATED"}})
	case r.URL.Path == "/availabilityDomains":
		answer(200, []map[string]string{{"name": "AD-1"}})
	default:
		s.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		answer(404, problem{"NotFound", r.URL.Path})
	}
}
