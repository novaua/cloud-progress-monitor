package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newsRig(t *testing.T) (*rig, func(lines ...string)) {
	r := newRig(t)
	r.s.newsFile = filepath.Join(r.dir, "news.jsonl")
	return r, func(lines ...string) {
		t.Helper()
		if err := os.WriteFile(r.s.newsFile, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (r *rig) news(rest string) string {
	return `{"time":"` + r.at.Add(-5*time.Minute).Format(time.RFC3339) + `",` + rest + `}`
}

func TestNews(t *testing.T) {
	r, set := newsRig(t)
	set(r.news(`"text":"tests are <b>green</b>"`), r.news(`"text":"start it","todo":true,"id":"pc"`), r.news(`"text":"stop it","todo":true,"id":"pc"`), "broken")
	if w := r.do("GET", "/news", nil); w.Code != 303 || strings.Contains(w.Body.String(), "start it") {
		t.Errorf("without a login: %d", w.Code)
	}
	r.login(password)
	get := func(path string) string {
		t.Helper()
		w := r.do("GET", path, nil)
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	b := get("/news")
	for _, s := range []string{"3 messages", "1 to do", "tests are &lt;b&gt;green&lt;/b&gt;", "To do:</strong> stop it", `class="old">start it`, "no longer current", "2026-12-23 11:55 UTC", "5 min ago", "Some of the news can&#39;t be read."} {
		if !strings.Contains(b, s) {
			t.Errorf("%q is missing in\n%s", s, b)
		}
	}
	if strings.Contains(b, "Page 1") {
		t.Error("pages for 3 messages")
	}
	// The machine list only links there.
	b = get("/")
	if !strings.Contains(b, `href="/news"`) || !strings.Contains(b, "(1 to do)") || strings.Contains(b, "stop it") {
		t.Errorf("the machine list:\n%s", b)
	}
	set(r.news(`"text":"a"`))
	if b = get("/"); !strings.Contains(b, `href="/news"`) || strings.Contains(b, "to do)") {
		t.Error("nothing is to be done")
	}
	r.s.newsFile = ""
	if b = get("/"); strings.Contains(b, "/news") {
		t.Error("a link without a file")
	}
	if b = get("/news"); !strings.Contains(b, "newsFile") {
		t.Error("it doesn't say that no file is set")
	}
}

func TestNewsPages(t *testing.T) {
	r, set := newsRig(t)
	r.login(password)
	for _, c := range []struct {
		all          int
		page         string
		first, last  int // numbers of the messages, 0: none
		at           string
		newer, older bool
	}{
		{0, "", 0, 0, "", false, false},
		{50, "", 50, 1, "", false, false},
		{51, "", 51, 2, "Page 1 of 2", false, true},
		{51, "?page=2", 1, 1, "Page 2 of 2", true, false},
		{101, "?page=2", 51, 2, "Page 2 of 3", true, true},
		{101, "?page=3", 1, 1, "Page 3 of 3", true, false},
		{101, "?page=99", 1, 1, "Page 3 of 3", true, false},
		{101, "?page=0", 101, 52, "Page 1 of 3", false, true},
		{101, "?page=-4", 101, 52, "Page 1 of 3", false, true},
		{101, "?page=x", 101, 52, "Page 1 of 3", false, true},
		{101, "?page=99999999999999999999999", 101, 52, "Page 1 of 3", false, true},
	} {
		var lines []string
		for i := range c.all {
			lines = append(lines, r.news(fmt.Sprintf(`"text":"message %d."`, i+1)))
		}
		set(lines...)
		w := r.do("GET", "/news"+c.page, nil)
		b := w.Body.String()
		count := strings.Count(b, "<li>")
		want := 0
		if c.all > 0 {
			want = c.first - c.last + 1
		}
		if w.Code != 200 || count != want {
			t.Errorf("%d%s: %d, %d messages, want %d", c.all, c.page, w.Code, count, want)
		}
		if c.all == 0 {
			if !strings.Contains(b, "There is no news.") {
				t.Errorf("no news:\n%s", b)
			}
			continue
		}
		first, last := strings.Index(b, fmt.Sprintf("message %d.", c.first)), strings.Index(b, fmt.Sprintf("message %d.", c.last))
		if first < 0 || last < first {
			t.Errorf("%d%s: not from %d to %d", c.all, c.page, c.first, c.last)
		}
		if !strings.Contains(b, c.at) || strings.Contains(b, ">Newer<") != c.newer || strings.Contains(b, ">Older<") != c.older {
			t.Errorf("%d%s: wrong links:\n%s", c.all, c.page, b)
		}
		if refresh := w.Header().Get("Refresh") != ""; refresh == c.newer {
			t.Errorf("%d%s: refresh %v", c.all, c.page, refresh)
		}
	}
}

func TestNewsPictures(t *testing.T) {
	r, set := newsRig(t)
	dir := filepath.Join(r.dir, "pictures")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const png = "\x89PNG\r\n\x1a\nrest"
	for name, what := range map[string]string{"pictures/core-jobs.png": png, "pictures/page.png": "<script>", "secret.png": png} {
		if err := os.WriteFile(filepath.Join(r.dir, name), []byte(what), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/news/picture/core-jobs.png"
	if w := r.do("GET", path, nil); w.Code != 303 || strings.Contains(w.Body.String(), "PNG") {
		t.Errorf("without a login: %d", w.Code)
	}
	r.login(password)
	set(r.news(`"text":"old","id":"a","pictures":["before.png"]`), r.news(`"text":"new","id":"a","pictures":["core-jobs.png"]`))
	w := r.do("GET", "/news", nil)
	b := w.Body.String()
	if !strings.Contains(b, `<img src="`+path+`"`) || !strings.Contains(b, "core jobs</span>") {
		t.Errorf("no picture:\n%s", b)
	}
	if strings.Contains(b, `src="/news/picture/before.png"`) || !strings.Contains(b, `href="/news/picture/before.png"`) {
		t.Errorf("a replaced message has only the link:\n%s", b)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self';") {
		t.Errorf("the browser wouldn't load it: %s", csp)
	}
	w = r.do("GET", path, nil)
	if w.Code != 200 || w.Body.String() != png || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Cache-Control") != "private, no-cache" || w.Header().Get("Last-Modified") == "" {
		t.Errorf("%d, %v", w.Code, w.Header())
	}
	for _, name := range []string{"none.png", "page.png", "..%2Fsecret.png", "..%2Fnews.jsonl"} {
		if w := r.do("GET", "/news/picture/"+name, nil); w.Code != 404 || strings.Contains(w.Body.String(), "rest") {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	r.s.newsFile = ""
	if w := r.do("GET", path, nil); w.Code != 404 {
		t.Errorf("without a file for news: %d", w.Code)
	}
}
