package web

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/monitor"
)

const password = "correct horse battery"

type rig struct {
	t      *testing.T
	s      *server
	h      http.Handler
	snap   monitor.Snapshot
	at     time.Time
	logs   bytes.Buffer
	cookie *http.Cookie
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, at: time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)}
	h, _ := hash(password, 10)
	s, err := newServer(h, func() monitor.Snapshot { return r.snap }, 3*time.Minute, slog.New(slog.NewTextHandler(&r.logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return r.at }
	r.s, r.h = s, s.handler()
	return r
}

func (r *rig) do(method, path string, form url.Values, change ...func(*http.Request)) *httptest.ResponseRecorder {
	q := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	q.Host = "127.0.0.1:8780"
	if form != nil {
		q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if r.cookie != nil {
		q.AddCookie(r.cookie)
	}
	for _, f := range change {
		f(q)
	}
	w := httptest.NewRecorder()
	r.h.ServeHTTP(w, q)
	return w
}

func (r *rig) login(p string) *httptest.ResponseRecorder {
	w := r.do("POST", "/login", url.Values{"password": {p}})
	if c := w.Result().Cookies(); len(c) == 1 && w.Code == 303 {
		r.cookie = c[0]
	}
	return w
}

func TestLogin(t *testing.T) {
	r := newRig(t)
	r.snap = monitor.Snapshot{Updated: r.at, Machines: []monitor.Machine{{Name: "hidden-machine"}}}
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, "hidden-machine") || !strings.Contains(b, "Log in") {
		t.Fatal("the page is open without a login")
	}
	if w := r.login("wrong"); w.Code != 401 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	if w := r.login(password); w.Code != 303 || !r.cookie.HttpOnly || r.cookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("login: %d %v", w.Code, r.cookie)
	}
	if b := r.do("GET", "/", nil).Body.String(); !strings.Contains(b, "hidden-machine") {
		t.Fatal("no page after the login")
	}
	if strings.Contains(r.logs.String(), password) || strings.Contains(r.logs.String(), r.cookie.Value) {
		t.Error("a secret is in the log")
	}
	r.do("POST", "/logout", nil)
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, "hidden-machine") {
		t.Error("the session outlives the logout")
	}
	r.login(password)
	r.at = r.at.Add(sessionTime)
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, "hidden-machine") {
		t.Error("the session doesn't end")
	}
}

func TestLockout(t *testing.T) {
	r := newRig(t)
	for range freeTries {
		if w := r.login("wrong"); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	if w := r.login(password); w.Code != 429 {
		t.Errorf("not locked: %d", w.Code)
	}
	r.at = r.at.Add(lockTime)
	if w := r.login(password); w.Code != 303 {
		t.Errorf("still locked: %d", w.Code)
	}
}

func TestRequestsRefused(t *testing.T) {
	r := newRig(t)
	for host, want := range map[string]int{"127.0.0.1:9": 200, "localhost:18780": 200, "[::1]:8780": 200,
		"evil.example:8780": 403, "10.0.0.5:8780": 403, "localhost.evil.example": 403, "": 403} {
		if w := r.do("GET", "/", nil, func(q *http.Request) { q.Host = host }); w.Code != want {
			t.Errorf("host %q: %d, want %d", host, w.Code, want)
		}
	}
	w := r.do("POST", "/login", url.Values{"password": {password}}, func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") })
	if w.Code != 403 {
		t.Errorf("cross-site post: %d", w.Code)
	}
}

func TestPage(t *testing.T) {
	r := newRig(t)
	r.login(password)
	body := func() string { return r.do("GET", "/", nil).Body.String() }
	has := func(what string, want ...string) {
		t.Helper()
		b := body()
		for _, s := range want {
			if !strings.Contains(b, s) {
				t.Errorf("%s: %q is missing in\n%s", what, s, b)
			}
		}
	}
	has("start", "Waiting for the first answer")
	r.snap.Err = "down"
	has("never read", "Oracle can't be read: down")
	r.snap = monitor.Snapshot{Updated: r.at, Machines: []monitor.Machine{
		{Name: "<script>x</script>", State: "RUNNING", OCPUs: 2, MemoryGB: 16, PerDay: 6.99, PriceKnown: true, Cost: 1.5, CostComplete: true, RunningSince: r.at},
		{Name: "odd", State: "STOPPED", PerDay: 0.36}}}
	has("machines", "&lt;script&gt;", "$6.99", "without machines of unknown price", "at least $0.00", "since before 2026-12-23 12:00 UTC", "2 OCPU, 16 GB")
	if strings.Contains(body(), "<script>") {
		t.Error("a name isn't escaped")
	}
	r.at = r.at.Add(10 * time.Minute)
	has("old", "This is old: the last update was 10 min ago")
	r.snap.Err = "timeout"
	has("error with old data", "timeout", "as of 2026-12-23 12:00 UTC", "$6.99")
}

func TestPasswordHash(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Error("a short password was accepted")
	}
	h, err := HashPassword(password)
	if err != nil || strings.Contains(h, password) {
		t.Fatal(h, err)
	}
	p, err := parseHash(h + "\n")
	if err != nil || !p.matches(password) || p.matches(password+"x") {
		t.Errorf("%v", err)
	}
	for _, bad := range []string{"", password, "pbkdf2-sha256$0$AAAAAAAAAAAAAAAA$x", "md5$1$a$b"} {
		if _, err := parseHash(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
