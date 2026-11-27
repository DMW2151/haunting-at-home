package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ollama/ollama/api"
	"golang.org/x/text/language"
	textmessage "golang.org/x/text/message"
	"pgregory.net/rapid"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// TestAnswer requires answer to read the number a solution ends with,
// however it is written and marked, and every reference solution to have one.
func TestAnswer(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		whole := rapid.Uint64Range(0, 9_999_999).Draw(t, "whole")
		frac := rapid.StringMatching(`[0-9]{0,2}`).Draw(t, "frac")
		neg := rapid.Bool().Draw(t, "negative")
		plain := strconv.FormatUint(whole, 10)
		written := plain
		if rapid.Bool().Draw(t, "separators") {
			written = textmessage.NewPrinter(language.English).Sprint(whole)
		}
		if rapid.Bool().Draw(t, "currency") {
			written = "$" + written
		}
		if frac != "" {
			plain, written = plain+"."+frac, written+"."+frac
		}
		if neg {
			plain, written = "-"+plain, "-"+written
		}
		var b strings.Builder
		for _, x := range rapid.SliceOfN(rapid.IntRange(-99, 9999), 0, 3).Draw(t, "earlier") {
			fmt.Fprintf(&b, "%d apples, ", x)
		}
		marker := rapid.SampledFrom([]string{"", "#### ", "Answer: ", "answer:"}).Draw(t, "marker")
		b.WriteString(marker)
		b.WriteString(written + rapid.SampledFrom([]string{"", ".", " dollars."}).Draw(t, "end"))

		want, _ := strconv.ParseFloat(plain, 64)
		if got, ok := answer(b.String()); !ok || got != want {
			t.Fatalf("answer(%q) = %v, %v; want %v", b.String(), got, ok, want)
		}
	})
	ps, err := problems(1 << 20)
	if err != nil || len(ps) != 1319 {
		t.Fatalf("problems: %d, %v; want the 1319 of the test set", len(ps), err)
	}
	for j, p := range ps {
		_, after, _ := strings.Cut(p.Answer, "#### ")
		want, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(after), ",", ""), 64)
		if got, ok := answer(p.Answer); err != nil || !ok || got != want {
			t.Errorf("problem %d: answer = %v, %v; want %s", j, got, ok, after)
		}
	}
}

// A reply is what a fake Ollama answers to a request. It is a status and,
// for a status of 200, the text of the solution.
type reply struct {
	status int
	text   string
}

// fakeOllama serves /api/chat as Ollama does and returns a model that asks
// it. answer is called with each request, the seed it carries and its
// question, and it may block until the request's context is done.
func fakeOllama(
	t *testing.T, answer func(r *http.Request, seed int, question string) reply,
) *model {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req api.ChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		seed, _ := req.Options["seed"].(float64)
		got := answer(r, int(seed), req.Messages[len(req.Messages)-1].Content)
		if got.status != http.StatusOK {
			http.Error(w, "fake failure", got.status)
			return
		}
		resp := api.ChatResponse{
			Message: api.Message{Role: "assistant", Content: got.text},
			Done:    true,
		}
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(ts.Close)
	lm, err := newModel(ts.URL, "fake", 0)
	if err != nil {
		t.Fatal(err)
	}
	return lm
}

// anyTask is a template for each task tuple of the job.
var anyTask = tuplespace.Template{
	Tag:    "task",
	Fields: []any{tuplespace.Any, tuplespace.Any, tuplespace.Any},
}

// TestGrade requires the tally to count right, first right and agreed
// problems as their criteria say, and a run of the farm to have the same
// right and first right problems, and every problem agreed.
func TestGrade(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 3).Draw(t, "n")
		farm := rapid.Bool().Draw(t, "farm")
		if farm {
			n = 1
		}
		values := rapid.SampledFrom([]string{"0", "1", "2", ""})
		var ps []problem
		var ds []srv.Decision[string]
		var truths []string
		for range rapid.IntRange(0, 6).Draw(t, "problems") {
			truth := values.Draw(t, "truth")
			if truth == "" {
				truth = "0"
			}
			ps = append(ps, problem{Answer: "work\n#### " + truth})
			truths = append(truths, truth)
			extra := rapid.IntRange(0, 2).Draw(t, "tiebreakers")
			if farm {
				extra = 0
			}
			answers := rapid.SliceOfN(values, n, n+extra).Draw(t, "answers")
			out := values.Draw(t, "output")
			if farm {
				out = answers[0]
			}
			ds = append(ds, srv.Decision[string]{Output: out, Answers: answers})
		}
		want := tally{Problems: len(ps)}
		for j, d := range ds {
			if d.Output == truths[j] {
				want.Right++
			}
			if d.Answers[0] == truths[j] {
				want.FirstRight++
			}
			if len(d.Answers) == n {
				want.Agreed++
			}
		}
		got := grade(ps, ds, n)
		if got != want {
			t.Fatalf("grade = %+v, want %+v", got, want)
		}
		if farm && (got.Right != got.FirstRight || got.Agreed != got.Problems) {
			t.Fatalf("grade of the farm = %+v, want Right = FirstRight and Agreed = Problems", got)
		}
	})
}

// TestNoNumberIsAVote requires a solution with no number to give the answer
// "", which wins the vote and is never right.
func TestNoNumberIsAVote(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lm := fakeOllama(t, func(*http.Request, int, string) reply {
		return reply{http.StatusOK, "I do not know."}
	})
	ps, err := problems(3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := eval(ctx, tuplespace.New(), lm, ps, srv.NewQuorum[attempt, string](2, 1), 3)
	if want := (tally{Problems: 3, Agreed: 3}); err != nil || got != want {
		t.Fatalf("eval = %+v, %v; want %+v", got, err, want)
	}
}

// TestModelFailureStopsTheRun requires a failed request of the only local
// worker to stop the run with an error and no tally.
func TestModelFailureStopsTheRun(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lm := fakeOllama(t, func(*http.Request, int, string) reply {
		return reply{status: http.StatusInternalServerError}
	})
	ps, err := problems(3)
	if err != nil {
		t.Fatal(err)
	}
	got, err := eval(ctx, tuplespace.New(), lm, ps, srv.NewQuorum[attempt, string](1, 0), 1)
	if err == nil || got != (tally{}) {
		t.Fatalf("eval = %+v, %v; want an error and no tally", got, err)
	}
}

// TestModelFailureCostsOneWorker requires a worker that joined over MCP
// and failed to end alone, and the coordinator to decide every problem with
// the worker that joins after it.
func TestModelFailureCostsOneWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	failing := fakeOllama(t, func(*http.Request, int, string) reply {
		return reply{status: http.StatusInternalServerError}
	})
	working := fakeOllama(t, func(*http.Request, int, string) reply {
		return reply{http.StatusOK, "Answer: 1"}
	})
	ps, err := problems(3)
	if err != nil {
		t.Fatal(err)
	}
	q := srv.NewQuorum[attempt, string](1, 0)
	q.Deadline = 100 * time.Millisecond
	s := tuplespace.New()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	shutdown := srv.Start(l, srv.Handler(s, nil))
	defer func() { _ = shutdown(ctx, time.Second) }()
	url := "http://" + l.Addr().String() + "/mcp"
	join := func(lm *model, prefix string) chan error {
		sp, err := client.Dial(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = sp.Close() })
		done := make(chan error, 1)
		go func() { done <- work(ctx, sp, lm, q, prefix, 1) }()
		return done
	}
	type graded struct {
		t   tally
		err error
	}
	coordinated := make(chan graded, 1)
	failed := join(failing, "failing")
	go func() {
		got, err := eval(ctx, s, working, ps, q, 0)
		coordinated <- graded{got, err}
	}()
	if err := <-failed; err == nil {
		t.Fatal("the worker whose model fails returned nil, want its error")
	}
	worked := join(working, "working")
	got := <-coordinated
	if want := (tally{Problems: 3, Agreed: 3}); got.err != nil || got.t.Problems != want.Problems ||
		got.t.Agreed != want.Agreed {
		t.Fatalf("eval = %+v, %v; want every problem decided by one answer", got.t, got.err)
	}
	if err := <-worked; err != nil {
		t.Fatalf("the worker whose model works returned %v, want nil", err)
	}
}

// TestEvalRefusesQuorum requires eval to return the error of QUORUM for an
// n less than 1 or an m less than 0, and to write no task.
func TestEvalRefusesQuorum(t *testing.T) {
	lm, err := newModel("http://127.0.0.1:1", "unused", 0)
	if err != nil {
		t.Fatal(err)
	}
	ps, err := problems(2)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []srv.Quorum[attempt, string]{
		srv.NewQuorum[attempt, string](0, 1),
		srv.NewQuorum[attempt, string](1, -1),
	} {
		s := tuplespace.New()
		_, err := eval(context.Background(), s, lm, ps, q, 1)
		if err == nil || !strings.Contains(err.Error(), "quorum: QUORUM") {
			t.Errorf("QUORUM(%d, %d): eval error = %v, want the error of QUORUM", q.N, q.M, err)
		}
		if _, found, err := s.Rdp(context.Background(), anyTask); found || err != nil {
			t.Errorf("QUORUM(%d, %d): Rdp of a task = %v, %v; want none", q.N, q.M, found, err)
		}
	}
}

// TestProblemsCount requires problems to return the number asked for, or the
// whole test set if more, and a run of no problems to have a percentage of 0.
func TestProblemsCount(t *testing.T) {
	for want, ask := range map[int]int{0: 0, 5: 5, 1319: 1 << 20} {
		if ps, err := problems(ask); err != nil || len(ps) != want {
			t.Errorf("problems(%d) = %d problems, %v; want %d", ask, len(ps), err, want)
		}
	}
	if got := grade(nil, nil, 1); got != (tally{}) || pct(got.Right, got.Problems) != 0 {
		t.Errorf("grade of no problems = %+v, pct = %v; want zeros", got, pct(0, 0))
	}
}
