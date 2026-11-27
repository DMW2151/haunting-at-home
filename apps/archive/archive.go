package main

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// protocol tells an agent how to take part. The coordinator writes it to
// the space as ("protocol", "archive", text).
//
//go:embed protocol.md
var protocol string

// httpClient waits two minutes for a reply to start. That is longer than
// a model's slowest verdict and as long as a large year's body takes.
var httpClient = &http.Client{Transport: func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = 2 * time.Minute
	return t
}()}

// An archive is the coordinator. It replays its collection through its
// space one year at a time, in chunks of size stories. Each chunk is one
// QUORUM(n, m) job. It keeps its finds in dir, with a marker for each chunk
// and year done, so that a restart resumes. It reads a year from the store
// at src. If src is empty, it fetches the year into dir/store. year, done
// and found record its progress. finds feed the stories page. kept holds
// each find's job and ID, so that a replayed chunk keeps no story twice.
type archive struct {
	space      *tuplespace.Space
	q          srv.Quorum[story, float64]
	collection collection
	dir, src   string
	size       int
	threshold  float64
	log        *log.Logger

	year, done, found atomic.Int64
	mu                sync.Mutex
	finds             []find
	kept              map[string]bool
}

// A find is a story that the vote decided is supernatural. It holds the
// story's collection, year, job, ID, decided output and votes.
type find struct {
	Source string    `json:"source"`
	Year   int       `json:"year"`
	Job    string    `json:"job"`
	ID     int       `json:"id"`
	P      float64   `json:"p"`
	Votes  []float64 `json:"votes"`
	story
}

// register adds the archive's progress to the metrics of the process.
func (a *archive) register() {
	prometheus.MustRegister(
		prometheus.NewGaugeFunc(
			prometheus.GaugeOpts{
				Name: "swarm_archive_year",
				Help: "The year being replayed.",
			},
			func() float64 { return float64(a.year.Load()) },
		),
		prometheus.NewCounterFunc(
			prometheus.CounterOpts{
				Name: "swarm_archive_stories_total",
				Help: "Stories decided.",
			},
			func() float64 { return float64(a.done.Load()) },
		),
		prometheus.NewCounterFunc(
			prometheus.CounterOpts{
				Name: "swarm_archive_found_total",
				Help: "Stories found supernatural.",
			},
			func() float64 { return float64(a.found.Load()) },
		),
	)
}

// run restores earlier finds. Then it replays the collection's years from
// from to to.
func (a *archive) run(ctx context.Context, from, to int) error {
	if err := a.space.Out(ctx, tuple("protocol", "archive", protocol)); err != nil {
		return err
	}
	if err := a.restore(ctx); err != nil {
		return err
	}
	c := a.collection
	for y := max(c.from, from); y <= min(c.to, to); y++ {
		mark := filepath.Join(a.dir, fmt.Sprintf("%s-%d.done", c.name, y))
		if _, err := os.Stat(mark); err == nil {
			continue
		}
		a.year.Store(int64(y))
		if err := a.replay(ctx, c, y); err != nil {
			return err
		}
		if err := os.WriteFile(mark, nil, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// replay decides year y of c a chunk at a time, skipping chunks done.
func (a *archive) replay(ctx context.Context, c collection, y int) error {
	r, err := a.read(ctx, c, y)
	if err != nil {
		return err
	}
	defer r.Close()
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("%s %d: %w", c.name, y, err)
	}
	dec := json.NewDecoder(gz)
	for k := 0; ; k++ {
		var ss []story
		for len(ss) < a.size {
			var s story
			if err := dec.Decode(&s); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return fmt.Errorf("%s %d: %w", c.name, y, err)
			}
			ss = append(ss, s)
		}
		if len(ss) == 0 {
			return nil
		}
		ch := chunk{
			c:       c,
			year:    y,
			k:       k,
			stories: ss,
		}
		mark := filepath.Join(a.dir, ch.job()+".done")
		if _, err := os.Stat(mark); err == nil {
			continue
		}
		if err := a.decide(ctx, ch); err != nil {
			return err
		}
		if err := os.WriteFile(mark, nil, 0o644); err != nil {
			return err
		}
	}
}

// A chunk holds the stories of one job, which is the kth chunk of a year
// of c.
type chunk struct {
	c       collection
	year, k int
	stories []story
}

// job names the chunk's job, such as newswire-1880-0.
func (ch chunk) job() string { return fmt.Sprintf("%s-%d-%d", ch.c.name, ch.year, ch.k) }

// decide runs ch as a job and keeps each find as it is decided. Then it
// clears the job from the space.
func (a *archive) decide(ctx context.Context, ch chunk) error {
	start, job := time.Now(), ch.job()
	if err := a.space.Out(ctx, tuple("batch", job)); err != nil {
		return err
	}
	found, q := 0, a.q
	q.Decided = func(id int, d srv.Decision[float64]) error {
		if d.Output < a.threshold || a.kept[fmt.Sprint(job, "/", id)] {
			return nil
		}
		found++
		return a.keep(
			ctx,
			find{
				Source: ch.c.title,
				Year:   ch.year,
				Job:    job,
				ID:     id,
				P:      d.Output,
				Votes:  d.Answers,
				story:  ch.stories[id],
			},
		)
	}
	if _, err := q.Decide(ctx, a.space, job, ch.stories); err != nil {
		return err
	}
	a.done.Add(int64(len(ch.stories)))
	if err := a.clear(ctx, job); err != nil {
		return err
	}
	a.log.Printf(
		"%s: %d stories, %d found, %s",
		job,
		len(ch.stories),
		found,
		time.Since(start).Round(time.Second),
	)
	return nil
}

// read opens year y of c as gzipped JSON lines of stories. It reads from
// the store or from its own copy. It tries every 10 seconds until it
// succeeds or ctx is done.
func (a *archive) read(ctx context.Context, c collection, y int) (io.ReadCloser, error) {
	for {
		r, err := a.open(ctx, c, y)
		if err == nil || ctx.Err() != nil {
			return r, err
		}
		a.log.Printf("%v; again in 10s", err)
		select {
		case <-time.After(10 * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (a *archive) open(ctx context.Context, c collection, y int) (io.ReadCloser, error) {
	if a.src == "" {
		p, err := cached(ctx, filepath.Join(a.dir, "store"), c, y)
		if err != nil {
			return nil, err
		}
		return os.Open(p)
	}
	url := fmt.Sprintf("%s%s/%d.jsonl.gz", a.src, c.name, y)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// keep writes a find to the space and appends it to found.jsonl.
func (a *archive) keep(ctx context.Context, f find) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	path := filepath.Join(a.dir, "found.jsonl")
	out, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := out.Write(append(b, '\n')); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	a.add(f)
	return a.space.Out(ctx, f.tuple())
}

// add records a find.
func (a *archive) add(f find) {
	a.found.Add(1)
	a.mu.Lock()
	a.finds = append(a.finds, f)
	a.mu.Unlock()
	if a.kept == nil {
		a.kept = map[string]bool{}
	}
	a.kept[fmt.Sprint(f.Job, "/", f.ID)] = true
}

// tuple returns f as ("found", year, date, papers, p, text).
func (f find) tuple() tuplespace.Tuple {
	return tuple("found", f.Year, f.Date, f.Papers, f.P, f.Text)
}

// restore writes the finds in found.jsonl to the space.
func (a *archive) restore(ctx context.Context) error {
	b, err := os.ReadFile(filepath.Join(a.dir, "found.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	for dec.More() {
		var f find
		if err := dec.Decode(&f); err != nil {
			return fmt.Errorf("found.jsonl: %w", err)
		}
		a.add(f)
		if err := a.space.Out(ctx, f.tuple()); err != nil {
			return err
		}
	}
	return nil
}

// clear removes a finished job's batch and tasks, so that a century of
// stories does not fill the space. The job's done and pills stay for late
// workers.
func (a *archive) clear(ctx context.Context, job string) error {
	w := tuplespace.Any
	for _, tmpl := range []tuplespace.Template{match("batch", job), match("task", job, w, w)} {
		for {
			_, found, err := a.space.Inp(ctx, tmpl)
			if err != nil {
				return err
			}
			if !found {
				break
			}
		}
	}
	return nil
}

func tuple(tag string, fields ...any) tuplespace.Tuple {
	return tuplespace.Tuple{Tag: tag, Fields: fields}
}

func match(tag string, fields ...any) tuplespace.Template {
	return tuplespace.Template{Tag: tag, Fields: fields}
}
