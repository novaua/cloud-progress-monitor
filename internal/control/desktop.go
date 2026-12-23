package control

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/oci"
)

// Desktop is what a Remote Desktop login needs, without the password.
type Desktop struct {
	Key, Name, State string
	IP               string // empty: not known yet
	LocalPort        int    // the tunnel's end on the user's computer
	Answers          monitor.Desktop
}

// Desktop finds the Windows machine with this key.
func (c *Control) Desktop(key string) (Desktop, error) {
	m, err := c.windows(key)
	if err != nil {
		return Desktop{}, err
	}
	d := Desktop{Key: key, Name: m.Name, State: m.State, Answers: m.Desktop}
	// The address becomes part of a command to copy.
	if a, err := netip.ParseAddr(m.IP); err == nil && a.Is4() {
		// A port of its own for each machine of a /24, so that two tunnels can be open.
		d.IP, d.LocalPort = a.String(), 33000+int(a.As4()[3])
	}
	return d, nil
}

func (c *Control) windows(key string) (monitor.Machine, error) {
	m, ok := c.machine(func(m monitor.Machine) bool { return Key(m.ID) == key })
	switch {
	case !ok || m.State == "TERMINATED":
		return m, errors.New("That machine isn't in the list any more.")
	case !m.Windows():
		return m, fmt.Errorf("%s isn't known to be a Windows machine.", m.Name)
	}
	return m, nil
}

// InitialPassword asks Oracle for the machine's first login. The log tells
// that it was asked for, never what it is.
func (c *Control) InitialPassword(ctx context.Context, key string) (oci.Credentials, error) {
	m, err := c.windows(key)
	if err != nil {
		return oci.Credentials{}, err
	}
	v, err := c.api.InitialCredentials(ctx, m.ID)
	var refused *oci.APIError
	switch {
	case errors.As(err, &refused) && refused.Status == http.StatusNotFound:
		err = errors.New("Oracle gives no initial password for this machine. A new one needs some minutes; otherwise the monitor's Oracle user may lack the right to read it.")
	case err == nil && v.Password == "":
		err = errors.New("Oracle's answer has no password in it.")
	}
	if err != nil {
		c.log.Warn("initial password not read", "machine", m.Name, "err", err)
		return oci.Credentials{}, err
	}
	c.log.Info("initial password shown", "machine", m.Name)
	return v, nil
}
