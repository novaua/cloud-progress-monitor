package oci

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type Subnet struct {
	ID                 string `json:"id"`
	Name               string `json:"displayName"`
	CIDR               string `json:"cidrBlock"`
	State              string `json:"lifecycleState"`
	AvailabilityDomain string `json:"availabilityDomain"` // empty: the whole region
	Private            bool   `json:"prohibitPublicIpOnVnic"`
}

// Launch is what a new instance is made from.
type Launch struct {
	Compartment        string `json:"compartmentId"`
	AvailabilityDomain string `json:"availabilityDomain"`
	Name               string `json:"displayName"`
	Shape              string `json:"shape"`
	ShapeConfig        struct {
		OCPUs    int `json:"ocpus"`
		MemoryGB int `json:"memoryInGBs"`
	} `json:"shapeConfig"`
	Source struct {
		Type     string `json:"sourceType"` // image
		ImageID  string `json:"imageId"`
		DiskGB   int    `json:"bootVolumeSizeInGBs"`
		VPUPerGB int    `json:"bootVolumeVpusPerGB"`
	} `json:"sourceDetails"`
	VNIC struct {
		SubnetID string `json:"subnetId"`
		PublicIP bool   `json:"assignPublicIp"`
	} `json:"createVnicDetails"`
	Tags map[string]string `json:"freeformTags,omitempty"`
}

func (c *Client) Subnets(ctx context.Context, compartment string) ([]Subnet, error) {
	return list[Subnet](ctx, c, "/subnets", url.Values{"compartmentId": {compartment}})
}

func (c *Client) AvailabilityDomains(ctx context.Context) ([]string, error) {
	var page []struct{ Name string }
	_, err := c.do(ctx, "GET", c.iam+"/availabilityDomains?"+url.Values{"compartmentId": {c.cfg.Tenancy}}.Encode(), nil, "", &page)
	var names []string
	for _, a := range page {
		names = append(names, a.Name)
	}
	return names, err
}

// LatestImage is the newest platform image of a system whose name starts with
// prefix and which runs on the shape.
func (c *Client) LatestImage(ctx context.Context, compartment, os, version, prefix, shape string) (id, name string, err error) {
	images, err := list[struct {
		ID    string `json:"id"`
		Name  string `json:"displayName"`
		State string `json:"lifecycleState"`
	}](ctx, c, "/images", url.Values{"compartmentId": {compartment}, "operatingSystem": {os},
		"operatingSystemVersion": {version}, "shape": {shape}, "sortBy": {"TIMECREATED"}, "sortOrder": {"DESC"}})
	if err != nil {
		return "", "", err
	}
	for _, i := range images {
		if i.State == "AVAILABLE" && strings.HasPrefix(i.Name, prefix) {
			return i.ID, i.Name, nil
		}
	}
	return "", "", errors.New("Oracle has no such image for this shape")
}

// Launch creates and starts an instance.
func (c *Client) Launch(ctx context.Context, l Launch, retryToken string) (Instance, error) {
	var i Instance
	body, err := json.Marshal(l)
	if err != nil {
		return i, err
	}
	err = c.post(ctx, "/instances", nil, body, retryToken, &i)
	return i, err
}

// Start starts a stopped instance.
func (c *Client) Start(ctx context.Context, id, retryToken string) (Instance, error) {
	return c.action(ctx, id, "START", retryToken)
}

// Stop asks the system to shut down; Oracle cuts the power after 15 minutes.
func (c *Client) Stop(ctx context.Context, id, retryToken string) (Instance, error) {
	return c.action(ctx, id, "SOFTSTOP", retryToken)
}

// Resize gives a stopped instance of a flexible shape another size. It stays
// stopped. If it runs after all, Oracle refuses instead of restarting it.
func (c *Client) Resize(ctx context.Context, id string, ocpus, memoryGB int, retryToken string) (i Instance, err error) {
	body, err := json.Marshal(map[string]any{
		"shapeConfig":               map[string]int{"ocpus": ocpus, "memoryInGBs": memoryGB},
		"updateOperationConstraint": "AVOID_DOWNTIME",
	})
	if err != nil {
		return i, err
	}
	_, err = c.do(ctx, http.MethodPut, c.base+"/instances/"+url.PathEscape(id), body, retryToken, &i)
	return i, err
}

// Terminate deletes an instance for good. Data volumes are always kept.
func (c *Client) Terminate(ctx context.Context, id string, keepBootVolume bool) error {
	q := url.Values{"preserveBootVolume": {strconv.FormatBool(keepBootVolume)}, "preserveDataVolumesCreatedAtLaunch": {"true"}}
	_, err := c.do(ctx, http.MethodDelete, c.base+"/instances/"+url.PathEscape(id)+"?"+q.Encode(), nil, "", nil)
	return err
}

func (c *Client) action(ctx context.Context, id, action, retryToken string) (i Instance, err error) {
	err = c.post(ctx, "/instances/"+url.PathEscape(id), url.Values{"action": {action}}, nil, retryToken, &i)
	return i, err
}

// Credentials are the first login of a Windows instance. They are secret:
// never log or save them.
type Credentials struct {
	User     string `json:"username"`
	Password string `json:"password"`
}

// InitialCredentials reads the login Oracle made for a Windows instance. It
// stays the same there after the password is changed in Windows.
func (c *Client) InitialCredentials(ctx context.Context, id string) (v Credentials, err error) {
	_, err = c.get(ctx, "/instances/"+url.PathEscape(id)+"/initialCredentials", nil, &v)
	return v, err
}
