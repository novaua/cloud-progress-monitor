package main

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

const password = "correct horse battery"

// swap replaces a standard stream for one test.
func swap(t *testing.T, stream **os.File, f *os.File) {
	old := *stream
	*stream = f
	t.Cleanup(func() { *stream = old; f.Close() })
}

// setup writes a config whose region doesn't exist: nothing reaches Oracle.
func setup(t *testing.T, more string) (file string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	write("key", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})))
	write("oci", "[DEFAULT]\nuser=u\ntenancy=t\nfingerprint=f\nregion=xx-test-1\nkey_file="+filepath.Join(dir, "key")+"\n")
	write("config.json", `{"listen":"127.0.0.1:0","ociConfig":"oci","stateFile":"state.json","passwordFile":"password","thisInstance":"none"`+more+`}`)
	return filepath.Join(dir, "config.json")
}

func typePassword(t *testing.T, file, text string) error {
	t.Helper()
	in := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(in, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(in)
	if err != nil {
		t.Fatal(err)
	}
	swap(t, &os.Stdin, f)
	return run([]string{"set-password", "-config", file})
}

func TestCommands(t *testing.T) {
	file := setup(t, "")
	for _, c := range []struct {
		args []string
		want string // empty: no error
	}{
		{nil, "no command"},
		{[]string{"help"}, ""},
		{[]string{"explode"}, "unknown command"},
		{[]string{"fetch", "-config", file, "more"}, `unexpected "more"`},
		{[]string{"fetch", "-config", file + ".none"}, "no such file"},
		{[]string{"fetch", "-config", file}, ""},
		{[]string{"serve", "-config", file}, "set-password first"},
	} {
		err := run(c.args)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%q: %v, want %q", c.args, err, c.want)
		}
	}
}

func TestSetPassword(t *testing.T) {
	file := setup(t, "")
	hash := filepath.Join(filepath.Dir(file), "password")
	for _, bad := range []string{"", "short\n"} {
		if typePassword(t, file, bad) == nil {
			t.Errorf("%q accepted", bad)
		}
		if _, err := os.Stat(hash); err == nil {
			t.Fatalf("%q was saved", bad)
		}
	}
	if err := typePassword(t, file, password); err != nil { // without a line end
		t.Fatal(err)
	}
	data, err := os.ReadFile(hash)
	if fi, _ := os.Stat(hash); err != nil || strings.Contains(string(data), password) || fi.Mode().Perm() != 0o600 {
		t.Errorf("%s %v", data, err)
	}
}

// From the password to the end: the page asks for a login, takes the password,
// says that Oracle can't be read, and SIGTERM ends it cleanly.
func TestServe(t *testing.T) {
	file := setup(t, `,"budget":{"total":100,"warnAt":70,"finishAt":90},"autoStop":[{"machine":"pc-1","afterMinutes":15,"activity":"a.json"}]`)
	if err := typePassword(t, file, password+"\r\n"); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	swap(t, &os.Stderr, w)
	addr := make(chan string, 1)
	go func() {
		at := regexp.MustCompile(`msg=running url=(\S+)`)
		for s := bufio.NewScanner(r); s.Scan(); {
			if m := at.FindStringSubmatch(s.Text()); m != nil {
				addr <- strings.Trim(m[1], `"`)
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { ended <- run([]string{"serve", "-config", file}) }()
	var page string
	select {
	case page = <-addr:
	case err := <-ended:
		t.Fatalf("it doesn't start: %v", err)
	case <-time.After(20 * time.Second):
		t.Fatal("it doesn't start")
	}
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(cookies []*http.Cookie) string {
		t.Helper()
		q, _ := http.NewRequest("GET", page, nil)
		for _, c := range cookies {
			q.AddCookie(c)
		}
		resp, err := client.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if b := get(nil); !strings.Contains(b, `type="password"`) || strings.Contains(b, "New machine") {
		t.Errorf("without a login:\n%s", b)
	}
	resp, err := client.PostForm(page+"login", url.Values{"password": {password}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if b := get(resp.Cookies()); !strings.Contains(b, "New machine") {
		t.Errorf("after the login (%d):\n%s", resp.StatusCode, b)
	}
	client.CloseIdleConnections()
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("it doesn't end")
	}
}

// What is broken is said at the start, not found out later.
func TestServeRefuses(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	for name, c := range map[string]struct {
		file, text, want string
	}{
		"password": {"password", "nonsense", "password file is not valid"},
		"account":  {"oci", "[other]", "no profile"},
		"state":    {"state.json", "{broken", "state.json"},
		"keep on":  {"keep.json", "{broken", "keep.json"},
		"port":     {"config.json", `{"listen":"` + ln.Addr().String() + `","ociConfig":"oci","stateFile":"state.json","passwordFile":"password","thisInstance":"none"}`, "in use"},
	} {
		t.Run(name, func(t *testing.T) {
			file := setup(t, "")
			if err := typePassword(t, file, password); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(filepath.Dir(file), c.file), []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := run([]string{"serve", "-config", file}); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%v, want %q", err, c.want)
			}
		})
	}
}
