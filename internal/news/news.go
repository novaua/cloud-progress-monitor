// Package news reads the file in which other programs leave short news for
// the pages.
package news

import (
	"bufio"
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
	maxText = 300
	maxLine = 16 << 10
)

// maxRead of the file's end is read: tens of thousands of messages. A
// variable for the tests.
var maxRead int64 = 8 << 20

// Item is one line of the file.
type Item struct {
	Time time.Time `json:"time"`
	Text string    `json:"text"`
	Todo bool      `json:"todo"` // the user has to do something
	// ID, if not empty: a later line with the same one takes this one's place.
	ID string `json:"id"`
	// Pictures are names of files in PictureDir.
	Pictures []string `json:"pictures"`

	Old bool `json:"-"` // a later line took its place
}

// Open tells whether the user still has to do it.
func (i Item) Open() bool { return i.Todo && !i.Old }

// News is what the file has.
type News struct {
	Items []Item // the newest first, with those that are replaced
	Todo  int    // how many are open
	Cut   bool   // the file is longer: older ones were left out
}

// Read reads the file. One that isn't there is no news. An error is for the
// page; what could be read comes with it.
func Read(file string) (News, error) {
	if file == "" {
		return News{}, nil
	}
	fi, err := os.Stat(file)
	if errors.Is(err, fs.ErrNotExist) {
		return News{}, nil
	}
	if err != nil {
		return News{}, errors.New("The news can't be read.")
	}
	if !fi.Mode().IsRegular() { // a pipe would block
		return News{}, errors.New("The news isn't in an ordinary file.")
	}
	f, err := os.Open(file)
	if err != nil {
		return News{}, errors.New("The news can't be read.")
	}
	defer f.Close()
	from := max(0, fi.Size()-maxRead)
	return parse(io.NewSectionReader(f, from, maxRead), from > 0)
}

// parse holds one line at a time. If cut, the first may be a part of one.
func parse(r io.Reader, cut bool) (News, error) {
	n := News{Cut: cut}
	bad := false
	last := map[string]int{} // by ID: the newest item, -1: taken back
	in := bufio.NewReaderSize(r, maxLine)
	for first := true; ; first = false {
		line, err := in.ReadSlice('\n')
		long := false
		for errors.Is(err, bufio.ErrBufferFull) {
			long = true
			_, err = in.ReadSlice('\n')
		}
		if err != nil && err != io.EOF {
			return News{}, errors.New("The news can't be read.")
		}
		if !(first && cut) {
			if long {
				bad = true
			} else if len(bytes.TrimSpace(line)) > 0 && !n.add(line, last) {
				bad = true
			}
		}
		if err == io.EOF {
			break
		}
	}
	slices.Reverse(n.Items)
	for _, it := range n.Items {
		if it.Open() {
			n.Todo++
		}
	}
	if bad {
		return n, errors.New("Some of the news can't be read.")
	}
	return n, nil
}

func (n *News) add(line []byte, last map[string]int) bool {
	var it Item
	if json.Unmarshal(line, &it) != nil || it.Time.IsZero() {
		return false
	}
	it.Text = clean(it.Text)
	all := len(it.Pictures)
	it.Pictures = slices.DeleteFunc(it.Pictures, func(p string) bool { return !pictureName.MatchString(p) })
	it.Pictures = it.Pictures[:min(len(it.Pictures), maxPictures)]
	at := -1
	if it.Text != "" { // without one it only takes back an earlier line
		at = len(n.Items)
	}
	if it.ID != "" {
		if i, ok := last[it.ID]; ok && i >= 0 {
			n.Items[i].Old = true
		}
		last[it.ID] = at
	}
	if at >= 0 {
		n.Items = append(n.Items, it)
	}
	return len(it.Pictures) == all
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
