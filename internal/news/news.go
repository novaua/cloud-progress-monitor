// Package news reads the file in which other programs leave short news for
// the page.
package news

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	maxRead  = 64 << 10 // of the file's end
	maxItems = 10
	maxText  = 300
)

// Item is one line of the file.
type Item struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
	Todo bool      `json:"todo"` // the user has to do something
	// ID, if not empty: a later line with the same one takes this one's place.
	ID string `json:"id"`
}

// Read returns the news: first what the user has to do, then the rest,
// each the newest first. A file that isn't there is no news. An error is
// for the page; what could be read comes with it.
func Read(file string) ([]Item, error) {
	if file == "" {
		return nil, nil
	}
	fi, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("The news can't be read.")
	}
	if !fi.Mode().IsRegular() { // a pipe would block
		return nil, errors.New("The news isn't in an ordinary file.")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, errors.New("The news can't be read.")
	}
	defer f.Close()
	from := max(0, fi.Size()-maxRead)
	data, err := io.ReadAll(io.NewSectionReader(f, from, maxRead))
	if err != nil {
		return nil, errors.New("The news can't be read.")
	}
	if from > 0 { // the first line may be cut
		_, data, _ = bytes.Cut(data, []byte("\n"))
	}
	return parse(data)
}

func parse(data []byte) ([]Item, error) {
	var todo, rest []Item
	bad := false
	seen := map[string]bool{}
	lines := bytes.Split(data, []byte("\n"))
	for _, line := range slices.Backward(lines) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var it Item
		if json.Unmarshal(line, &it) != nil || it.Time.IsZero() {
			bad = true
			continue
		}
		if it.ID != "" {
			if seen[it.ID] {
				continue
			}
			seen[it.ID] = true
		}
		if it.Text = clean(it.Text); it.Text == "" { // only takes back an earlier line
			continue
		}
		if it.Todo {
			todo = append(todo, it)
		} else {
			rest = append(rest, it)
		}
	}
	all := append(todo, rest...)
	var err error
	if bad {
		err = errors.New("Some of the news can't be read.")
	}
	return all[:min(len(all), maxItems)], err
}

func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, s))
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText]) + "…"
	}
	return s
}
