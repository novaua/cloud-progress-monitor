package oci

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

func testClient(t *testing.T, h http.HandlerFunc) *Client {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	c := NewClient(&Config{User: "u", Tenancy: "t", Fingerprint: "f", Region: "xx-test-1", Key: testKey()})
	c.base = s.URL + "/20160918"
	return c
}

var authHeader = regexp.MustCompile(`^Signature version="1",keyId="t/u/f",algorithm="rsa-sha256",headers="date \(request-target\) host",signature="([^"]+)"$`)

func TestSignedAndPaged(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		m := authHeader.FindStringSubmatch(r.Header.Get("Authorization"))
		if r.Method != "GET" || m == nil {
			t.Errorf("%s %q", r.Method, r.Header.Get("Authorization"))
			return
		}
		sig, _ := base64.StdEncoding.DecodeString(m[1])
		sum := sha256.Sum256([]byte("date: " + r.Header.Get("Date") + "\n(request-target): get " + r.RequestURI + "\nhost: " + r.Host))
		if err := rsa.VerifyPKCS1v15(&testKey().PublicKey, crypto.SHA256, sum[:], sig); err != nil {
			t.Errorf("signature of %s: %v", r.RequestURI, err)
		}
		if r.URL.Query().Get("compartmentId") != "a b/c" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("opc-next-page", "p+2")
			fmt.Fprint(w, `[{"id":"1","displayName":"one","shapeConfig":{"ocpus":2,"memoryInGBs":16}}]`)
			return
		}
		fmt.Fprint(w, `[{"id":"2"}]`)
	})
	got, err := c.Instances(t.Context(), "a b/c")
	if err != nil || len(got) != 2 || got[0].Name != "one" || got[0].ShapeConfig.MemoryGB != 16 || got[1].ID != "2" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestErrors(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/limited"):
			w.WriteHeader(429)
			fmt.Fprint(w, `{"code":"TooManyRequests","message":"slow down"}`)
		case strings.HasSuffix(r.URL.Path, "/moved"):
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		case strings.HasSuffix(r.URL.Path, "/elsewhere"):
			t.Error("followed a redirect")
		case strings.HasSuffix(r.URL.Path, "/instances"):
			w.Header().Set("opc-next-page", "again")
			fmt.Fprint(w, `[]`)
		default:
			fmt.Fprint(w, `<html>`)
		}
	})
	var e *APIError
	if _, err := c.VNIC(t.Context(), "limited"); !errors.As(err, &e) || e.Status != 429 || e.Code != "TooManyRequests" {
		t.Errorf("limited: %v", err)
	}
	if _, err := c.VNIC(t.Context(), "moved"); !errors.As(err, &e) || e.Status != 302 {
		t.Errorf("moved: %v", err)
	}
	if _, err := c.VNIC(t.Context(), "bad"); err == nil {
		t.Error("bad JSON accepted")
	}
	if _, err := c.Instances(t.Context(), "x"); err == nil || !strings.Contains(err.Error(), "too many pages") {
		t.Errorf("endless pages: %v", err)
	}
	if _, _, err := c.LatestImage(t.Context(), "x", "Windows", "1", "W", "S"); err == nil {
		t.Error("a list of images that can't be read was accepted")
	}
	c.base = "http://127.0.0.1:1"
	if _, err := c.VNIC(t.Context(), "secret-id"); err == nil || strings.Contains(err.Error(), "secret-id") {
		t.Errorf("unreachable: %v", err)
	}
}

func TestLoadConfig(t *testing.T) {
	dir := t.TempDir()
	der, _ := x509.MarshalPKCS8PrivateKey(testKey())
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	k8 := write("k8", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))+"OCI_API_KEY\n")
	k1 := write("k1", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey())})))
	enc := write("enc", string(pem.EncodeToMemory(&pem.Block{Type: "ENCRYPTED PRIVATE KEY", Bytes: der})))
	profile := func(name, region, key string) string {
		return "[" + name + "]\n# comment\nuser = u=1\ntenancy=t\nfingerprint=f\nregion=" + region + "\nkey_file=" + key + "\n"
	}
	f := write("config", profile("DEFAULT", "eu-test-1", k8)+profile("other", "us-test-2", k1)+
		profile("encrypted", "eu-test-1", enc)+profile("evil", "x.example.com/", k8)+"[empty]\n")
	if c, err := LoadConfig(f, ""); err != nil || c.User != "u=1" || c.Region != "eu-test-1" {
		t.Errorf("DEFAULT: %+v %v", c, err)
	}
	if c, err := LoadConfig(f, "other"); err != nil || c.Region != "us-test-2" {
		t.Errorf("other: %+v %v", c, err)
	}
	for _, p := range []string{"encrypted", "evil", "empty", "missing"} {
		if _, err := LoadConfig(f, p); err == nil {
			t.Errorf("%s accepted", p)
		}
	}
}
