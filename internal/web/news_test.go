package web

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNews(t *testing.T) {
	r := newRig(t)
	file := filepath.Join(r.dir, "news.jsonl")
	r.s.newsFile = file
	set := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := r.at.Add(-5 * 60e9).UTC().Format("2006-01-02T15:04:05Z")
	set(`{"time":"` + at + `","text":"secret plan"}`)
	if b := r.do("GET", "/", nil).Body.String(); strings.Contains(b, "secret plan") {
		t.Error("news without a login")
	}
	r.login(password)
	get := func() string { return r.do("GET", "/", nil).Body.String() }

	set(`{"time":"` + at + `","text":"tests are <b>green</b>"}` + "\n" + `{"time":"` + at + `","text":"start it","todo":true}` + "\nbroken\n")
	b := get()
	for _, s := range []string{"<h2 class=\"first\">News", "tests are &lt;b&gt;green&lt;/b&gt;", "To do:</strong> start it", "5 min ago", "Some of the news can&#39;t be read."} {
		if !strings.Contains(b, s) {
			t.Errorf("%q is missing in\n%s", s, b)
		}
	}
	if strings.Index(b, "start it") > strings.Index(b, "tests are") {
		t.Error("what is to be done isn't first")
	}
	if os.Remove(file); strings.Contains(get(), "News") {
		t.Error("a heading without news")
	}
}
