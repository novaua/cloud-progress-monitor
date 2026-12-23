package control

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const metadataURL = "http://169.254.169.254/opc/v2/instance/id"

// Self returns a function that asks Oracle's metadata service which instance
// this is, until it knows. setting is "auto", "none" (not at Oracle) or an ID.
func Self(setting string) func(context.Context) (string, error) { return selfAt(setting, metadataURL) }

func selfAt(setting, url string) func(context.Context) (string, error) {
	switch setting {
	case "", "auto":
	case "none":
		return func(context.Context) (string, error) { return "", nil }
	default:
		return func(context.Context) (string, error) { return setting, nil }
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{Proxy: nil}}
	var mu sync.Mutex
	var id string
	return func(ctx context.Context) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if id != "" {
			return id, nil
		}
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		r.Header.Set("Authorization", "Bearer Oracle")
		resp, err := client.Do(r)
		if err != nil {
			return "", errors.New("the metadata service doesn't answer")
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
		got := strings.TrimSpace(string(body))
		if err != nil || resp.StatusCode != http.StatusOK || !strings.HasPrefix(got, "ocid1.instance.") {
			return "", fmt.Errorf("the metadata service answered %d", resp.StatusCode)
		}
		id = got
		return id, nil
	}
}
