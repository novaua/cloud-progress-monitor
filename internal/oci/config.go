// Package oci is a minimal client for the Oracle Cloud Infrastructure REST
// API: it reads, and it creates, starts, stops and deletes
// instances.
package oci

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Config is one profile of an OCI CLI configuration file.
type Config struct {
	User, Tenancy, Fingerprint, Region string
	Key                                *rsa.PrivateKey
}

var regionName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)+$`)

// LoadConfig reads a profile ("DEFAULT" when empty) and its key. Errors never
// contain values from the file.
func LoadConfig(file, profile string) (*Config, error) {
	if profile == "" {
		profile = "DEFAULT"
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	values, found := map[string]string{}, false
	section := ""
	for line := range strings.Lines(string(data)) {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' && line[len(line)-1] == ']' {
			section = strings.TrimSpace(line[1 : len(line)-1])
			found = found || section == profile
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && section == profile {
			values[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if !found {
		return nil, fmt.Errorf("%s: no profile %q", file, profile)
	}
	for _, k := range []string{"user", "tenancy", "fingerprint", "region", "key_file"} {
		if values[k] == "" {
			return nil, fmt.Errorf("%s: %s is missing in profile %q", file, k, profile)
		}
	}
	if !regionName.MatchString(values["region"]) { // it becomes part of the host name
		return nil, fmt.Errorf("%s: the region is not a region name", file)
	}
	keyFile := values["key_file"]
	if rest, ok := strings.CutPrefix(keyFile, "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		keyFile = filepath.Join(home, rest)
	}
	key, err := loadKey(keyFile)
	if err != nil {
		return nil, fmt.Errorf("API key: %w", err)
	}
	return &Config{User: values["user"], Tenancy: values["tenancy"], Fingerprint: values["fingerprint"],
		Region: values["region"], Key: key}, nil
}

func loadKey(file string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("not a PEM file")
	}
	switch {
	case block.Type == "ENCRYPTED PRIVATE KEY" || block.Headers["DEK-Info"] != "":
		return nil, errors.New("a key with a passphrase is not supported")
	case block.Type == "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("not an RSA key")
	}
	return key, nil
}
