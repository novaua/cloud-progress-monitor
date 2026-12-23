package oci

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	maxBody  = 8 << 20
	maxPages = 50
)

// Client reads from the Core Services API of one region.
type Client struct {
	cfg  *Config
	http *http.Client
	base string // https://iaas.<region>.oraclecloud.com/20160918
	now  func() time.Time
}

func NewClient(cfg *Config) *Client {
	return &Client{
		cfg:  cfg,
		base: "https://iaas." + cfg.Region + ".oraclecloud.com/20160918",
		now:  time.Now,
		http: &http.Client{
			Timeout: 20 * time.Second,
			// A signed request must not follow a redirect to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Tenancy is the root compartment.
func (c *Client) Tenancy() string { return c.cfg.Tenancy }

// APIError is an answer other than 200.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("Oracle API: %d %s: %s", e.Status, e.Code, e.Message)
}

// sign adds the headers of OCI's request signature, version 1.
func (c *Client) sign(r *http.Request) error {
	date := c.now().UTC().Format(http.TimeFormat)
	r.Header.Set("Date", date)
	text := "date: " + date + "\n(request-target): get " + r.URL.RequestURI() + "\nhost: " + r.URL.Host
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.cfg.Key, crypto.SHA256, sum[:])
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", fmt.Sprintf(
		`Signature version="1",keyId="%s/%s/%s",algorithm="rsa-sha256",headers="date (request-target) host",signature="%s"`,
		c.cfg.Tenancy, c.cfg.User, c.cfg.Fingerprint, base64.StdEncoding.EncodeToString(sig)))
	return nil
}

// get reads one page into out and returns the token of the next one.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) (next string, err error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	r.Header.Set("Accept", "application/json")
	if err := c.sign(r); err != nil {
		return "", err
	}
	resp, err := c.http.Do(r)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // without the URL: it has the compartment's ID
			err = ue.Err
		}
		return "", fmt.Errorf("Oracle API: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return "", fmt.Errorf("Oracle API: %w", err)
	}
	if len(body) > maxBody {
		return "", errors.New("Oracle API: the answer is too large")
	}
	if resp.StatusCode != http.StatusOK {
		e := &APIError{Status: resp.StatusCode}
		var m struct{ Code, Message string }
		if json.Unmarshal(body, &m) == nil {
			e.Code, e.Message = m.Code, m.Message
		}
		return "", e
	}
	if err := json.Unmarshal(body, out); err != nil {
		return "", fmt.Errorf("Oracle API: %w", err)
	}
	return resp.Header.Get("Opc-Next-Page"), nil
}

func list[T any](ctx context.Context, c *Client, path string, q url.Values) ([]T, error) {
	var all []T
	q.Set("limit", "100")
	for range maxPages {
		var page []T
		next, err := c.get(ctx, path, q, &page)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if next == "" {
			return all, nil
		}
		q.Set("page", next)
	}
	return nil, errors.New("Oracle API: too many pages")
}

type Instance struct {
	ID                 string    `json:"id"`
	Name               string    `json:"displayName"`
	State              string    `json:"lifecycleState"`
	Shape              string    `json:"shape"`
	Created            time.Time `json:"timeCreated"`
	AvailabilityDomain string    `json:"availabilityDomain"`
	ShapeConfig        struct {
		OCPUs    float64 `json:"ocpus"`
		MemoryGB float64 `json:"memoryInGBs"`
	} `json:"shapeConfig"`
	Source struct {
		Type    string `json:"sourceType"`
		ImageID string `json:"imageId"`
	} `json:"sourceDetails"`
}

type VNICAttachment struct {
	InstanceID string `json:"instanceId"`
	VNICID     string `json:"vnicId"`
	State      string `json:"lifecycleState"`
}

type VNIC struct {
	PrivateIP string `json:"privateIp"`
	Primary   bool   `json:"isPrimary"`
}

type Image struct {
	OS        string `json:"operatingSystem"`
	OSVersion string `json:"operatingSystemVersion"`
}

type BootVolumeAttachment struct {
	InstanceID   string `json:"instanceId"`
	BootVolumeID string `json:"bootVolumeId"`
	State        string `json:"lifecycleState"`
}

type BootVolume struct {
	SizeGB   float64 `json:"sizeInGBs"`
	VPUPerGB float64 `json:"vpusPerGB"`
}

func (c *Client) Instances(ctx context.Context, compartment string) ([]Instance, error) {
	return list[Instance](ctx, c, "/instances", url.Values{"compartmentId": {compartment}})
}

func (c *Client) VNICAttachments(ctx context.Context, compartment string) ([]VNICAttachment, error) {
	return list[VNICAttachment](ctx, c, "/vnicAttachments", url.Values{"compartmentId": {compartment}})
}

func (c *Client) BootVolumeAttachments(ctx context.Context, compartment, ad string) ([]BootVolumeAttachment, error) {
	return list[BootVolumeAttachment](ctx, c, "/bootVolumeAttachments",
		url.Values{"compartmentId": {compartment}, "availabilityDomain": {ad}})
}

func one[T any](ctx context.Context, c *Client, path, id string) (v T, err error) {
	_, err = c.get(ctx, path+url.PathEscape(id), nil, &v)
	return v, err
}

func (c *Client) VNIC(ctx context.Context, id string) (VNIC, error) {
	return one[VNIC](ctx, c, "/vnics/", id)
}

func (c *Client) Image(ctx context.Context, id string) (Image, error) {
	return one[Image](ctx, c, "/images/", id)
}

func (c *Client) BootVolume(ctx context.Context, id string) (BootVolume, error) {
	return one[BootVolume](ctx, c, "/bootVolumes/", id)
}
