package main

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// years are NewsWire files in the dataset's form, by year. 1882 is
// missing.
var years = map[int]string{
	1880: `[{"dates": ["Sep-23-1880"], "article": "A sea serpent was seen", "cleaned_article": "",
	         "cluster_size": 5, "ner_words": ["A"], "ner_labels": ["O"]},
	        {"dates": ["Feb-23-1880"], "article": "SENATE adjourned", "cluster_size": 8}]`,
	1881: `[{"dates": ["Jan-02-1881"], "article": "a ghost walks",
	         "cleaned_article": "A ghost walks", "cluster_size": 3}]`,
}

// TestArchive replays three years, one story a job, under QUORUM(2, 1) to
// three workers over MCP. Their model is a stand-in for llama-server that
// finds ghosts and serpents. One worker is contrary, so the others outvote
// it. Then the test replays the years again from the same progress, with
// 1880 and its serpent's job not marked done, as if the archive had stopped
// in that job. The job is decided again, nothing is kept twice, and no year
// is fetched twice.
func TestArchive(t *testing.T) {
	var fetches atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches.Add(1)
		for y, body := range years {
			if strings.HasSuffix(r.URL.Path, fmt.Sprintf("/%d_data_clean.json", y)) {
				_, _ = io.WriteString(w, body)
				return
			}
		}
		http.NotFound(w, r)
	}))
	defer src.Close()
	dir := t.TempDir()
	for run := range 2 {
		if run == 1 {
			_ = os.Remove(filepath.Join(dir, "newswire-1880.done"))
			_ = os.Remove(filepath.Join(dir, "newswire-1880-0.done"))
		}
		found := replay(t, dir, testCollection(src.URL+"/"))
		if strings.Join(found, " | ") != "A sea serpent was seen | A ghost walks" {
			t.Errorf("found %q", found)
		}
	}
	if fetches.Load() != 3 {
		t.Errorf("%d fetches, want one for each year, though 1882 is missing", fetches.Load())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "found.jsonl"))
	if n := strings.Count(string(b), "\n"); n != 2 {
		t.Errorf("found.jsonl has %d lines, want 2:\n%s", n, b)
	}
}

// testCollection is NewsWire, read from url.
func testCollection(url string) collection {
	c := newsWire
	c.url = url
	return c
}

// replay serves a space, runs three workers against it, replays 1880 to
// 1882 of c, a story a job, with progress in dir, and returns the texts of
// the stories found in the space.
func replay(t *testing.T, dir string, c collection) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := tuplespace.New()
	shutdown := srv.Start(l, srv.Handler(s, nil))
	defer func() {
		if err := shutdown(context.Background(), 0); err != nil {
			t.Error(err)
		}
	}()
	sp, err := client.Dial(ctx, "http://"+l.Addr().String()+"/mcp")
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()
	honest, contrary := fakeModel(false), fakeModel(true)
	defer honest.Close()
	defer contrary.Close()
	var workers sync.WaitGroup
	for i, m := range []string{honest.URL, honest.URL, contrary.URL} {
		lm := model{url: m, timeout: time.Minute}
		workers.Go(func() { _ = work(ctx, sp, lm, fmt.Sprint("seer-", i)) })
	}

	a := &archive{
		space:      s,
		q:          srv.NewQuorum[story, float64](2, 1),
		collection: c,
		dir:        dir,
		size:       1,
		threshold:  0.5,
		log:        log.New(io.Discard, "", 0),
	}
	if err := a.run(ctx, 1880, 1882); err != nil {
		t.Fatal(err)
	}
	cancel()
	workers.Wait()
	w, now := tuplespace.Any, context.Background()
	var found []string
	for {
		f, ok, err := s.Inp(now, match("found", w, w, w, w, w))
		if err != nil || !ok {
			break
		}
		found = append(found, f.Fields[4].(string))
	}
	if _, left, _ := s.Rdp(now, match("task", w, w, w)); left {
		t.Error("tasks are left in the space after their jobs")
	}
	if _, ok, _ := s.Rdp(now, match("protocol", "archive", w)); !ok {
		t.Error("the space lacks the protocol agents follow")
	}
	return found
}

// TestStore checks the storage shim. It fetches a year from its source the
// first time it is asked for, and it serves the year's stories after that.
// It serves a year the source lacks as a year with no stories. It serves
// nothing but NewsWire's years.
func TestStore(t *testing.T) {
	var reads atomic.Int32
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if strings.HasSuffix(r.URL.Path, "/1880_data_clean.json") {
			_, _ = io.WriteString(w, years[1880])
			return
		}
		http.NotFound(w, r)
	}))
	defer src.Close()
	shim := httptest.NewServer(store(t.TempDir(), testCollection(src.URL+"/")))
	defer shim.Close()
	get := func(path string) (int, []story) {
		res, err := http.Get(shim.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var ss []story
		if gz, err := gzip.NewReader(res.Body); err == nil {
			for dec := json.NewDecoder(gz); ; {
				var s story
				if dec.Decode(&s) != nil {
					break
				}
				ss = append(ss, s)
			}
		}
		return res.StatusCode, ss
	}
	for range 2 {
		code, ss := get("/newswire/1880.jsonl.gz")
		serpent := story{Date: "Sep-23-1880", Papers: 5, Text: "A sea serpent was seen"}
		if code != http.StatusOK || len(ss) != 2 || ss[0] != serpent {
			t.Errorf("GET 1880 = %d, %+v", code, ss)
		}
	}
	if code, ss := get("/newswire/1882.jsonl.gz"); code != http.StatusOK || len(ss) != 0 {
		t.Errorf("GET 1882, which the source lacks = %d, %+v; want none", code, ss)
	}
	for _, path := range []string{"/newswire/go.mod", "/nothing/1880.jsonl.gz"} {
		if code, _ := get(path); code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, code)
		}
	}
	if reads.Load() != 2 {
		t.Errorf("%d reads of the source, want one for 1880 and one for 1882", reads.Load())
	}
}

// TestStories checks the stories page. It shows the finds newest first,
// with their text escaped. It shows at most ?n= finds, and only those that
// contain ?q= in any case. It serves the same finds as JSON.
func TestStories(t *testing.T) {
	a := &archive{space: tuplespace.New(), dir: t.TempDir()}
	ctx := context.Background()
	for _, f := range []find{
		{Year: 1880, P: 1, Votes: []float64{1, 1},
			story: story{Date: "Sep-23-1880", Papers: 5, Text: "A sea serpent"}},
		{Year: 1881, P: 1, Votes: []float64{1, 0, 1},
			story: story{Date: "Jan-02-1881", Papers: 3, Text: "<b>A ghost</b>"}},
	} {
		if err := a.keep(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stories", a.stories)
	mux.HandleFunc("GET /stories.json", a.stories)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	get := func(path string) string {
		res, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	page := get("/stories")
	ghost, serpent := strings.Index(page, "&lt;b&gt;A ghost"), strings.Index(page, "A sea serpent")
	if ghost < 0 || serpent < 0 || ghost > serpent {
		t.Errorf("/stories: want the ghost, escaped, before the serpent:\n%s", page)
	}
	page = get("/stories?n=1")
	if strings.Contains(page, "serpent") || !strings.Contains(page, "A ghost") {
		t.Errorf("/stories?n=1 shows more than the latest:\n%s", page)
	}
	page = get("/stories?q=SERPENT")
	if !strings.Contains(page, "A sea serpent") || strings.Contains(page, "A ghost") {
		t.Errorf("/stories?q=SERPENT shows more or less than the serpent:\n%s", page)
	}
	var finds []find
	if err := json.Unmarshal([]byte(get("/stories.json")), &finds); err != nil || len(finds) != 2 ||
		finds[0].Year != 1881 {
		t.Errorf("/stories.json = %+v, %v; want both, newest first", finds, err)
	}
	if err := json.Unmarshal([]byte(get("/stories.json?q=Ghost")), &finds); err != nil ||
		len(finds) != 1 || finds[0].Year != 1881 {
		t.Errorf("/stories.json?q=Ghost = %+v, %v; want the ghost alone", finds, err)
	}
}

// A policyCase is a call that the deployed policy allows or refuses its caller.
type policyCase struct {
	who   tuplespace.Caller
	op    tuplespace.Op
	tmpl  tuplespace.Template
	allow bool
}

// A decisionRequest is what a worker asks llama-server, as far as fakeModel
// reads it.
type decisionRequest struct {
	State map[string]string `json:"state"`
}

// fakeModel is a stand-in for llama-server. It says a story is
// supernatural with probability 0.9 if a ghost or a serpent is in it, and
// with probability 0.1 if not. A contrary model says the opposite.
func fakeModel(contrary bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req decisionRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		story := req.State["story"]
		p := 0.1
		if (strings.Contains(story, "ghost") || strings.Contains(story, "serpent")) != contrary {
			p = 0.9
		}
		_, _ = fmt.Fprintf(w, `{"answers": {"supernatural": {"type": "noul", "noul": %v}}}`, p)
	}))
}

// TestPolicy checks the archive's policy. A token gives a guest its name.
// For any guest, job, story and verdict, the guest may read anything, and
// may join, take and answer only under its own name. It may not write a
// find or remove a task. The coordinator may do anything. A tokens file
// that does not parse is refused.
func TestPolicy(t *testing.T) {
	const me = "h2o-lightning-4b-6f1c2e4a-93b1-4c6e-a1f0-2d7e5b8c9a10"
	sum := sha256.Sum256([]byte("secret"))
	tokens := filepath.Join(t.TempDir(), "tokens")
	if err := os.WriteFile(
		tokens,
		[]byte(hex.EncodeToString(sum[:])+" "+me+" guest\n\n"),
		0o600,
	); err != nil {
		t.Fatal(err)
	}
	policy := newPolicy()
	if err := grant(policy, tokens); err != nil {
		t.Fatal(err)
	}
	ctx, err := policy.Admit(context.Background(), "secret", "")
	guest, _ := tuplespace.CallerOf(ctx)
	if err != nil || guest.Name != me || guest.Role != policy.Roles["guest"] {
		t.Fatalf("the token's caller = %+v, %v; want %s, a guest", guest, err, me)
	}
	coordinator := tuplespace.Caller{Name: "ops", Role: policy.Roles["coordinator"]}
	num, w := tuplespace.Formal{Type: "number"}, tuplespace.Any
	rapid.Check(t, func(t *rapid.T) {
		name := rapid.StringMatching(`[a-z0-9-]{1,40}`)
		me := name.Draw(t, "me")
		other := rapid.SampledFrom([]string{me, name.Draw(t, "other")}).Draw(t, "other")
		guest := tuplespace.Caller{Name: me, Role: policy.Roles["guest"]}
		job := rapid.StringMatching(`newswire-1[89][0-9]{2}-[0-9]`).Draw(t, "job")
		id := rapid.IntRange(0, 4999).Draw(t, "id")
		verdict := rapid.SampledFrom([]int{-1, 0, 1}).Draw(t, "verdict")
		for _, tc := range []policyCase{
			{guest, tuplespace.OpRd, match("task", job, id, w), true},
			{guest, tuplespace.OpOut, match("worker", job, other), other == me},
			{guest, tuplespace.OpTake, match("assign", job, id, other), other == me},
			{guest, tuplespace.OpTake, match("assign", job, num, w), false},
			{guest, tuplespace.OpOut, match("answer", job, id, other, verdict), other == me},
			{guest, tuplespace.OpOut, match("found", 1880, "x", 1, 0.9, "x"), false},
			{guest, tuplespace.OpIn, match("task", job, id, w), false},
			{coordinator, tuplespace.OpIn, match("task", job, id, w), true},
		} {
			if got := tc.who.Allows(tc.op, tc.tmpl); got != tc.allow {
				t.Fatalf("%s %s %v = %v, want %v", tc.who.Name, tc.op, tc.tmpl, got, tc.allow)
			}
		}
	})
	for _, bad := range []string{"abc " + me + " guest", "only two"} {
		_ = os.WriteFile(tokens, []byte(bad), 0o600)
		if grant(newPolicy(), tokens) == nil {
			t.Errorf("grant(%q) took it", bad)
		}
	}
}
