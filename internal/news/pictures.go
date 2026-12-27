package news

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	maxPictures    = 20       // of one message
	maxPictureSize = 10 << 20 // bytes
)

// pictureName is a plain file name: no folders, nothing hidden.
var pictureName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}\.(png|jpg)$`)

// ErrNoPicture: there is none of this name, or it isn't one that is shown.
var ErrNoPicture = errors.New("There is no such picture.")

// Picture is an open file.
type Picture struct {
	io.ReadSeekCloser
	Type string // image/png or image/jpeg, by what is in it
	Time time.Time
}

// PictureDir is the folder of the pictures: beside the file with the news.
func PictureDir(file string) string { return filepath.Join(filepath.Dir(file), "pictures") }

// OpenPicture opens a picture in the folder. Links aren't followed, and only
// PNG and JPEG files are opened, whatever their names say.
func OpenPicture(dir, name string) (*Picture, error) {
	if !pictureName.MatchString(name) {
		return nil, ErrNoPicture
	}
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxPictureSize { // a pipe would block
		return nil, ErrNoPicture
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrNoPicture
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head) // an error shows as another type
	kind := http.DetectContentType(head[:n])
	if _, err := f.Seek(0, io.SeekStart); err != nil || kind != "image/png" && kind != "image/jpeg" {
		f.Close()
		return nil, ErrNoPicture
	}
	return &Picture{f, kind, fi.ModTime()}, nil
}
