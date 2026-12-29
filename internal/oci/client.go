package oci

import (
	"bytes"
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
	"strconv"
	"strings"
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
	iam  string // https://identity.<region>.oraclecloud.com/20160918
	now  func() time.Time
}

func NewClient(cfg *Config) *Client {
	return &Client{
		cfg:  cfg,
		base: "https://iaas." + cfg.Region + ".oraclecloud.com/20160918",
		iam:  "https://identity." + cfg.Region + ".oraclecloud.com/20160918",
		now:  time.Now,
		http: &http.Client{
			Timeout: 20 * time.Second,
			// A signed request must not follow a redirect to another host.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// SetBase sends every request to another server, such as a simulated API.
func (c *Client) SetBase(url string) { c.base, c.iam = url, url }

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

// sign adds the headers of OCI's request signature, version 1. A POST or
// PUT signs its body too, also an empty one.
func (c *Client) sign(r *http.Request, body []byte) error {
	date := c.now().UTC().Format(http.TimeFormat)
	r.Header.Set("Date", date)
	names := "date (request-target) host"
	text := "date: " + date + "\n(request-target): " + strings.ToLower(r.Method) + " " + r.URL.RequestURI() + "\nhost: " + r.URL.Host
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		h := sha256.Sum256(body)
		digest := base64.StdEncoding.EncodeToString(h[:])
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Content-Sha256", digest)
		names += " x-content-sha256 content-type content-length"
		text += "\nx-content-sha256: " + digest + "\ncontent-type: application/json\ncontent-length: " + strconv.Itoa(len(body))
	}
	sum := sha256.Sum256([]byte(text))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.cfg.Key, crypto.SHA256, sum[:])
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", fmt.Sprintf(
		`Signature version="1",keyId="%s/%s/%s",algorithm="rsa-sha256",headers="%s",signature="%s"`,
		c.cfg.Tenancy, c.cfg.User, c.cfg.Fingerprint, names, base64.StdEncoding.EncodeToString(sig)))
	return nil
}

// get reads one page into out and returns the token of the next one.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) (next string, err error) {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return c.do(ctx, http.MethodGet, u, nil, "", out)
}

// post sends one change. The retry token lets the same change be sent again
// without being made twice.
func (c *Client) post(ctx context.Context, path string, q url.Values, body []byte, retryToken string, out any) error {
	u := c.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	_, err := c.do(ctx, http.MethodPost, u, body, retryToken, out)
	return err
}

func (c *Client) do(ctx context.Context, method, u string, content []byte, retryToken string, out any) (next string, err error) {
	r, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(content))
	if err != nil {
		return "", err
	}
	r.Header.Set("Accept", "application/json")
	if retryToken != "" {
		r.Header.Set("Opc-Retry-Token", retryToken)
	}
	if err := c.sign(r, content); err != nil {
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
	if method == http.MethodDelete && resp.StatusCode == http.StatusNoContent {
		return "", nil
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

// Volume is a data drive or a boot disk in a list of all of them.
type Volume struct {
	ID       string    `json:"id"`
	Name     string    `json:"displayName"`
	State    string    `json:"lifecycleState"`
	Created  time.Time `json:"timeCreated"`
	SizeGB   float64   `json:"sizeInGBs"`
	VPUPerGB float64   `json:"vpusPerGB"`
}

type VolumeAttachment struct {
	InstanceID string `json:"instanceId"`
	VolumeID   string `json:"volumeId"`
	State      string `json:"lifecycleState"`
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

// Volumes are the data drives of a compartment, attached or not.
func (c *Client) Volumes(ctx context.Context, compartment string) ([]Volume, error) {
	return list[Volume](ctx, c, "/volumes", url.Values{"compartmentId": {compartment}})
}

// BootVolumes are the boot disks of a compartment, with a machine or not.
func (c *Client) BootVolumes(ctx context.Context, compartment string) ([]Volume, error) {
	return list[Volume](ctx, c, "/bootVolumes", url.Values{"compartmentId": {compartment}})
}

func (c *Client) VolumeAttachments(ctx context.Context, compartment string) ([]VolumeAttachment, error) {
	return list[VolumeAttachment](ctx, c, "/volumeAttachments", url.Values{"compartmentId": {compartment}})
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
