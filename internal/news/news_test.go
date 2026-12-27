package news

import (
	"fmt"
	"io"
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

// texts marks what is to be done with ! and what is replaced with -.
func texts(items []Item) string {
	var s []string
	for _, it := range items {
		mark := ""
		if it.Open() {
			mark = "!"
		} else if it.Old {
			mark = "-"
		}
		s = append(s, mark+it.Text)
	}
	return strings.Join(s, "|")
}

func TestRead(t *testing.T) {
	long := line(1, `"text":"`+strings.Repeat("x", 3*maxLine)+`"`)
	for _, c := range []struct {
		name  string
		lines []string
		want  string
		todo  int
		bad   bool
	}{
		{"the newest first", []string{line(1, `"text":"a","todo":true`), line(2, `"text":"b"`), line(3, `"text":"c","todo":true`)}, "!c|b|!a", 2, false},
		{"replaced", []string{line(1, `"text":"start it","todo":true,"id":"pc"`), line(2, `"text":"b"`), line(3, `"text":"stop it","todo":true,"id":"pc"`), line(4, `"text":"done","id":"pc"`)}, "done|-stop it|b|-start it", 0, false},
		{"ended, then used again", []string{line(1, `"text":"start it","todo":true,"id":"pc"`), line(2, `"id":"pc"`), line(3, `"text":"again","todo":true,"id":"pc"`)}, "!again|-start it", 1, false},
		{"another id", []string{line(1, `"text":"a","todo":true,"id":"x"`), line(2, `"id":"y"`)}, "!a", 1, false},
		{"broken lines", []string{`{"time":"2026-`, line(1, `"text":"a"`), `{"text":"no time"}`, "", "x"}, "a", 0, true},
		{"a line too long", []string{line(1, `"text":"a"`), long, line(2, `"text":"b"`)}, "b|a", 0, true},
		{"unprintable", []string{line(1, `"text":" a\u0000\u202eb\n "`)}, "ab", 0, false},
		{"empty", nil, "", 0, false},
	} {
		got, err := Read(write(t, c.lines...))
		if texts(got.Items) != c.want || got.Todo != c.todo || got.Cut || (err != nil) != c.bad {
			t.Errorf("%s: %q, %d to do, %v; want %q", c.name, texts(got.Items), got.Todo, err, c.want)
		}
	}
}

func TestReadLimits(t *testing.T) {
	defer func(n int64) { maxRead = n }(maxRead)
	var lines []string
	for i := range 100 {
		lines = append(lines, line(i%60, fmt.Sprintf(`"text":"n%d %s"`, i, strings.Repeat("ü", 400))))
	}
	file := write(t, lines...)
	got, err := Read(file)
	if err != nil || len(got.Items) != 100 || got.Cut || len([]rune(got.Items[0].Text)) != maxText+1 {
		t.Errorf("%d items, cut %v, %v", len(got.Items), got.Cut, err)
	}
	maxRead = 10_000 // begins inside a line
	got, err = Read(file)
	if err != nil || !got.Cut || len(got.Items) < 5 || len(got.Items) > 20 || !strings.HasPrefix(got.Items[0].Text, "n99 ") {
		t.Errorf("%d items, cut %v, %v", len(got.Items), got.Cut, err)
	}
}

func TestReadNoFile(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"", filepath.Join(dir, "none")} {
		if got, err := Read(f); got.Items != nil || err != nil {
			t.Errorf("%q: %v, %v", f, got, err)
		}
	}
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{dir, pipe, filepath.Join(write(t), "under-a-file")} {
		if got, err := Read(f); got.Items != nil || err == nil {
			t.Errorf("%s: %v, %v", f, got, err)
		}
	}
	if os.Getuid() != 0 {
		f := write(t, line(1, `"text":"a"`))
		os.Chmod(f, 0)
		if got, err := Read(f); got.Items != nil || err == nil {
			t.Errorf("without the right to read: %v, %v", got, err)
		}
	}
}

func TestPictureNames(t *testing.T) {
	n, err := Read(write(t, line(1, `"text":"a","pictures":["one.png","Two_2.jpg"]`)))
	if err != nil || strings.Join(n.Items[0].Pictures, " ") != "one.png Two_2.jpg" {
		t.Errorf("%v, %v", n.Items, err)
	}
	many := `"p.png"` + strings.Repeat(`,"p.png"`, maxPictures)
	for _, c := range []struct {
		names string
		left  int
	}{
		{`"../news.png","ok.png"`, 1}, {`"a/b.png"`, 0}, {`".hidden.png"`, 0}, {`"a.svg"`, 0}, {`"a.png\n"`, 0}, {`""`, 0}, {many, maxPictures},
	} {
		n, err := Read(write(t, line(1, `"text":"a","pictures":[`+c.names+`]`)))
		if err == nil || len(n.Items) != 1 || len(n.Items[0].Pictures) != c.left {
			t.Errorf("%s: %v, %v", c.names, n.Items, err)
		}
	}
}

func TestOpenPicture(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pictures")
	png, jpg := "\x89PNG\r\n\x1a\nrest", "\xff\xd8\xffrest"
	put := func(name, what string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(what), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "folder.png"), 0o700); err != nil {
		t.Fatal(err)
	}
	put("a.png", png)
	put("b.png", jpg) // by what is in it
	put("page.png", "<html><script>")
	put("empty.png", "")
	put("closed.png", png)
	put("big.png", png)
	put("../secret.png", png)
	for _, err := range []error{
		os.Truncate(filepath.Join(dir, "big.png"), maxPictureSize+1),
		os.Symlink("../secret.png", filepath.Join(dir, "link.png")),
		syscall.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600),
		os.Chmod(filepath.Join(dir, "closed.png"), 0),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, kind := range map[string]string{"a.png": "image/png", "b.png": "image/jpeg"} {
		p, err := OpenPicture(dir, name)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		b, err := io.ReadAll(p)
		if p.Close(); err != nil || p.Type != kind || !strings.HasSuffix(string(b), "rest") || len(b) < 7 || p.Time.IsZero() {
			t.Errorf("%s: %s, %q, %v", name, p.Type, b, err)
		}
	}
	names := []string{"none.png", "folder.png", "page.png", "empty.png", "big.png", "link.png", "pipe.png", "../secret.png", "", "."}
	if os.Getuid() != 0 { // root may read everything
		names = append(names, "closed.png")
	}
	for _, name := range names {
		if p, err := OpenPicture(dir, name); err != ErrNoPicture {
			t.Errorf("%q: %v, %v", name, p, err)
		}
	}
}
