package main

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// A story is a task. It holds the date, the number of papers that ran the
// story, the paper's name when there is just one, and the text.
type story struct {
	Date   string `json:"date"`
	Papers int    `json:"papers"`
	Paper  string `json:"paper,omitempty"`
	Text   string `json:"text"`
}

// A collection is a dataset of stories on Hugging Face that is read one
// year at a time. url is where its year files are.
type collection struct {
	name, title, url string
	from, to         int
}

// newsWire is NewsWire, the collection the archive reads. It holds the
// wire stories of U.S. papers from 1878 to 1977.
var newsWire = collection{
	name:  "newswire",
	title: "NewsWire",
	url:   "https://huggingface.co/datasets/dell-research-harvard/newswire/resolve/main/",
	from:  1878,
	to:    1977,
}

// newswire reads a NewsWire year file. The file is a JSON array of
// stories. Each story has its dates, the papers that ran it and its text,
// which is cleaned where it can be.
func newswire(r io.Reader, emit func(story) error) error {
	dec := json.NewDecoder(r)
	if _, err := dec.Token(); err != nil { // The array's [.
		return err
	}
	for dec.More() {
		var a wireStory
		if err := dec.Decode(&a); err != nil {
			return err
		}
		s := story{Papers: a.Papers, Text: a.Cleaned}
		if s.Text == "" {
			s.Text = a.Article
		}
		if len(a.Dates) > 0 {
			s.Date = a.Dates[0]
		}
		if err := emit(s); err != nil {
			return err
		}
	}
	return nil
}

// A wireStory is a story in a NewsWire year file. It holds the dates, the
// text, cleaned where it can be, and the papers that ran it.
type wireStory struct {
	Dates   []string `json:"dates"`
	Article string   `json:"article"`
	Cleaned string   `json:"cleaned_article"`
	Papers  int      `json:"cluster_size"`
}

// fetching lets one year be fetched at a time, so that each year is
// fetched once.
var fetching sync.Mutex

// cached returns the path under dir of year y of c, as gzipped JSON lines
// of stories. The first time a year is asked for, cached fetches and
// converts it. A year that c lacks has no stories.
func cached(ctx context.Context, dir string, c collection, y int) (string, error) {
	fetching.Lock()
	defer fetching.Unlock()
	p := filepath.Join(dir, c.name, fmt.Sprintf("%d.jsonl.gz", y))
	if _, err := os.Stat(p); err == nil {
		return p, nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	url := fmt.Sprintf("%s%d_data_clean.json", c.url, y)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return "", fmt.Errorf("%s: %s", url, resp.Status)
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".fetch-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // Gone once renamed.
	gz := gzip.NewWriter(tmp)
	enc := json.NewEncoder(gz)
	if resp.StatusCode == http.StatusOK {
		err = newswire(resp.Body, func(s story) error { return enc.Encode(s) })
	}
	if err := errors.Join(err, gz.Close(), tmp.Close()); err != nil {
		return "", fmt.Errorf("%s: %w", url, err)
	}
	return p, os.Rename(tmp.Name(), p)
}

// store returns a handler that serves year y of c at /NAME/y.jsonl.gz,
// where NAME is c's name, from its copy under dir.
func store(dir string, c collection) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /"+c.name+"/{file}", func(w http.ResponseWriter, r *http.Request) {
		y, err := strconv.Atoi(strings.TrimSuffix(r.PathValue("file"), ".jsonl.gz"))
		if err != nil || !strings.HasSuffix(r.PathValue("file"), ".jsonl.gz") {
			http.NotFound(w, r)
			return
		}
		p, err := cached(r.Context(), dir, c, y)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		http.ServeFile(w, r, p)
	})
	return mux
}
