// Package web is the pages. They are meant for a loopback address, reached
// through an SSH tunnel.
package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/novaua/cloud-progress-monitor/internal/control"
	"github.com/novaua/cloud-progress-monitor/internal/monitor"
	"github.com/novaua/cloud-progress-monitor/internal/projects"
)

//go:embed *.html style.css
var files embed.FS

const cookie = "cloudmon"

type server struct {
	auth  *auth
	snap  func() monitor.Snapshot
	ctl   *control.Control
	stale time.Duration
	log   *slog.Logger
	now   func() time.Time
	tmpl  *template.Template
	css   []byte

	projects func() []projects.Status
	budget   *monitor.Budget // nil: none
	newsFile string          // may be empty
	newsMu   sync.Mutex
	runsFile string // may be empty
	sshHost  string // how the user's computer reaches this one; may be empty
}

// New makes the handler. Data older than stale is shown as old. sshHost is
// for the tunnel command, and may be empty, as newsFile and runsFile; budget may be nil.
func New(passwordHash, sshHost, newsFile, runsFile string, budget *monitor.Budget, snap func() monitor.Snapshot, watched func() []projects.Status, ctl *control.Control, stale time.Duration, log *slog.Logger) (http.Handler, error) {
	s, err := newServer(passwordHash, sshHost, snap, watched, ctl, stale, log)
	if err != nil {
		return nil, err
	}
	s.budget, s.newsFile, s.runsFile = budget, newsFile, runsFile
	return s.handler(), nil
}

func newServer(passwordHash, sshHost string, snap func() monitor.Snapshot, watched func() []projects.Status, ctl *control.Control, stale time.Duration, log *slog.Logger) (*server, error) {
	h, err := parseHash(passwordHash)
	if err != nil {
		return nil, err
	}
	s := &server{sshHost: sshHost, projects: watched, snap: snap, ctl: ctl, stale: stale, log: log, now: time.Now}
	s.auth = &auth{hash: h, now: func() time.Time { return s.now() }, sessions: map[[32]byte]time.Time{}}
	s.tmpl, err = template.New("").Funcs(template.FuncMap{
		"usd":     func(f float64) string { return fmt.Sprintf("$%.2f", f) },
		"num":     func(f float64) string { return fmt.Sprintf("%g", f) },
		"utc":     func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") },
		"ago":     func(t time.Time) string { return span(s.now().Sub(t)) },
		"span":    span,
		"key":     control.Key,
		"caption": caption,
		"auto": func(m monitor.Machine) *control.AutoStatus {
			if a, ok := ctl.AutoStatus(m); ok {
				return &a
			}
			return nil
		},
	}).ParseFS(files, "*.html")
	if err != nil {
		return nil, err
	}
	s.css, err = files.ReadFile("style.css")
	return s, err
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /style.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Write(s.css)
	})
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("POST /login", s.login)
	mux.HandleFunc("POST /logout", s.logout)
	mux.HandleFunc("GET /create", s.need(s.createForm))
	mux.HandleFunc("POST /create", s.need(s.createCheck))
	mux.HandleFunc("GET /delete", s.need(s.deleteForm))
	mux.HandleFunc("POST /delete", s.need(s.deleteCheck))
	mux.HandleFunc("GET /resize", s.need(s.resizeForm))
	mux.HandleFunc("POST /resize", s.need(s.resizeCheck))
	mux.HandleFunc("GET /project", s.need(s.project))
	mux.HandleFunc("GET /news", s.need(s.newsPage))
	mux.HandleFunc("GET /runs", s.need(s.runsPage))
	mux.HandleFunc("GET /news/picture/{name}", s.need(s.newsPicture))
	mux.HandleFunc("GET /desktop", s.need(s.desktop))
	mux.HandleFunc("POST /desktop/password", s.need(s.desktopPassword))
	mux.HandleFunc("POST /confirm", s.need(s.confirm))
	mux.HandleFunc("POST /run", s.need(s.run))
	mux.HandleFunc("POST /keep", s.need(s.keep))
	return secure(http.NewCrossOriginProtection().Handler(mux))
}

// secure refuses host names other than this computer's own (DNS rebinding)
// and sets the headers.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		if !loopback(r.Host) {
			http.Error(w, "open this page as http://127.0.0.1:<port>", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		next.ServeHTTP(w, r)
	})
}

func loopback(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

func (s *server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookie)
	return err == nil && s.auth.valid(c.Value)
}

type pageData struct {
	monitor.Snapshot
	Old    bool
	PerDay float64
	Exact  bool // every machine's and drive's price is known
	Max    float64
	Recent []control.Entry
	Budget *budgetData // nil: none

	News bool // there is a page of it
	Todo int  // in the news

	HasRuns bool // there is a page of them
	Running []runData

	Projects []projectData
}

func (s *server) page(w http.ResponseWriter, r *http.Request) {
	if !s.loggedIn(r) {
		s.render(w, http.StatusOK, "login.html", "")
		return
	}
	d := pageData{Snapshot: s.snap(), Exact: true, Max: s.ctl.MaxPerDay(), Recent: s.ctl.Recent(8), Projects: s.projectList()}
	d.Old = !d.Updated.IsZero() && s.now().Sub(d.Updated) > s.stale
	for _, m := range d.Machines {
		if m.State == "TERMINATED" {
			continue
		}
		if m.PriceKnown {
			d.PerDay += m.PerDay
		} else {
			d.Exact = false
		}
	}
	for _, v := range d.Drives {
		if v.PriceKnown {
			d.PerDay += v.PerDay
		} else {
			d.Exact = false
		}
	}
	d.Exact = d.Exact && d.DrivesErr == ""
	if d.News = s.newsFile != ""; d.News {
		n, _ := s.readNews() // its page shows the error
		d.Todo = n.Todo
	}
	if d.HasRuns = s.runsFile != ""; d.HasRuns {
		list, _ := s.runList() // its page shows the error
		for _, r := range list {
			if r.On() {
				d.Running = append(d.Running, r)
			}
		}
	}
	if s.budget != nil {
		d.Budget = newBudget(*s.budget, &d)
	}
	w.Header().Set("Refresh", "30")
	s.render(w, http.StatusOK, "page.html", d)
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	token, err := s.auth.login(r.PostFormValue("password"))
	if err != nil {
		s.log.Warn("login refused", "err", err)
		status := http.StatusUnauthorized
		if err == errLocked {
			status = http.StatusTooManyRequests
		}
		s.render(w, status, "login.html", err.Error())
		return
	}
	s.log.Info("login")
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTime.Seconds())})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookie); err == nil {
		s.auth.logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *server) render(w http.ResponseWriter, status int, name string, data any) {
	var b bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&b, name, data); err != nil {
		s.log.Error("page", "err", err)
		http.Error(w, "the page can't be shown; see the log", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b.Bytes())
}

func span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(max(0, d).Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d days %d h", int(d.Hours())/24, int(d.Hours())%24)
}
