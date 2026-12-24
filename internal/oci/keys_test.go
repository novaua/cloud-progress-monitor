package oci

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestKeyFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	write := func(name, s string) string {
		p := filepath.Join(home, name)
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ec, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	write("ec", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ec})))
	write("half", string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ec[:20]})))
	write("text", "no key")
	write("good", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey())})))
	for key, want := range map[string]string{"good": "", "ec": "not an RSA key", "half": "asn1", "text": "not a PEM file", "none": "no such file"} {
		f := write("config", "[DEFAULT]\nuser=u\ntenancy=t\nfingerprint=f\nregion=xx-test-1\nkey_file=~/"+key+"\n")
		c, err := LoadConfig(f, "")
		if want == "" && (err != nil || c.Key == nil) || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", key, err, want)
		}
	}
	if _, err := LoadConfig(filepath.Join(home, "nothing"), ""); err == nil {
		t.Error("a missing file was accepted")
	}
}
