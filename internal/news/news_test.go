package news

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func write(t *testing.T, lines ...string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "news.jsonl")
	if err := os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func line(min int, rest string) string {
	return fmt.Sprintf(`{"time":"2026-12-25T10:%02d:00Z",%s}`, min, rest)
}

func texts(items []Item) string {
	var s []string
	for _, it := range items {
		s = append(s, it.Text)
	}
	return strings.Join(s, "|")
}

func TestRead(t *testing.T) {
	for _, c := range []struct {
		name  string
		lines []string
		want  string
		bad   bool
	}{
		{"what is to be done first, then the newest", []string{line(1, `"text":"a","todo":true`), line(2, `"text":"b"`), line(3, `"text":"c"`), line(4, `"text":"d","todo":true`)}, "d|a|c|b", false},
		{"replaced", []string{line(1, `"text":"start it","todo":true,"id":"pc"`), line(2, `"text":"b"`), line(3, `"text":"stop it","id":"pc"`)}, "stop it|b", false},
		{"taken back", []string{line(1, `"text":"start it","todo":true,"id":"pc"`), line(2, `"text":"b"`), line(3, `"id":"pc"`)}, "b", false},
		{"broken lines", []string{`{"time":"2026-`, line(1, `"text":"a"`), `{"text":"no time"}`, "", "x"}, "a", true},
		{"unprintable", []string{line(1, `"text":" a\u0000\u202eb\n "`)}, "ab", false},
		{"empty", nil, "", false},
	} {
		got, err := Read(write(t, c.lines...))
		if texts(got) != c.want || (err != nil) != c.bad {
			t.Errorf("%s: %q, %v; want %q", c.name, texts(got), err, c.want)
		}
	}
}

func TestReadLimits(t *testing.T) {
	var lines []string
	for i := range 2000 {
		lines = append(lines, line(i%60, fmt.Sprintf(`"text":"n%d %s"`, i, strings.Repeat("ü", 400))))
	}
	got, err := Read(write(t, lines...))
	if err != nil || len(got) != maxItems || !strings.HasPrefix(got[0].Text, "n1999 ") || len([]rune(got[0].Text)) != maxText+1 {
		t.Errorf("%d items, %v", len(got), err)
	}
}

func TestReadNoFile(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"", filepath.Join(dir, "none")} {
		if got, err := Read(f); got != nil || err != nil {
			t.Errorf("%q: %v, %v", f, got, err)
		}
	}
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{dir, pipe, filepath.Join(write(t), "under-a-file")} {
		if got, err := Read(f); got != nil || err == nil {
			t.Errorf("%s: %v, %v", f, got, err)
		}
	}
	if os.Getuid() != 0 {
		f := write(t, line(1, `"text":"a"`))
		os.Chmod(f, 0)
		if got, err := Read(f); got != nil || err == nil {
			t.Errorf("without the right to read: %v, %v", got, err)
		}
	}
}
