package web

import (
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/novaua/cloud-progress-monitor/internal/news"
)

const newsPerPage = 50

type newsData struct {
	news.News
	Err         string
	Set         bool // a file is named in the config
	Page, Pages int
	All         int
}

func (d newsData) Newer() int { return d.Page - 1 }
func (d newsData) Older() int { return d.Page + 1 }

// caption makes a picture's text of its file name: "core-jobs.png" is "core jobs".
func caption(name string) string {
	return strings.ReplaceAll(strings.TrimSuffix(name, filepath.Ext(name)), "-", " ")
}

func (s *server) newsPicture(w http.ResponseWriter, r *http.Request) {
	if s.newsFile == "" {
		http.NotFound(w, r)
		return
	}
	p, err := news.OpenPicture(news.PictureDir(s.newsFile), r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	defer p.Close()
	w.Header().Set("Content-Type", p.Type)
	// The page loads itself again and again: the browser keeps the picture,
	// and asks each time whether it has changed.
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", p.Time, p)
}

// readNews reads the file for one request at a time: a big one needs memory.
func (s *server) readNews() (news.News, error) {
	s.newsMu.Lock()
	defer s.newsMu.Unlock()
	return news.Read(s.newsFile)
}

func (s *server) newsPage(w http.ResponseWriter, r *http.Request) {
	n, err := s.readNews()
	d := newsData{News: n, Set: s.newsFile != "", All: len(n.Items)}
	if err != nil {
		d.Err = err.Error()
	}
	d.Pages = max(1, (d.All+newsPerPage-1)/newsPerPage)
	// No number is the first page, one too high the last.
	d.Page, err = strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil {
		d.Page = 1
	}
	d.Page = min(max(d.Page, 1), d.Pages)
	from := (d.Page - 1) * newsPerPage
	d.Items = d.Items[from:min(from+newsPerPage, d.All)]
	if d.Page == 1 { // others would move under the reader
		w.Header().Set("Refresh", "30")
	}
	s.render(w, http.StatusOK, "news.html", d)
}
