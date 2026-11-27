package srv_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"pgregory.net/rapid"

	"github.com/dmw2151/haunting-at-home/client"
	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

const (
	lease    = 5 * time.Second
	deadline = 10 * time.Second
)

// TestDecisionsFollowRules runs QUORUM(n, m) with workers that join late,
// work slowly, take one assignment and vanish, answer twice, or answer
// unasked. Every task must be decided by the rule from the answers of
// distinct working workers, and every worker must stop after the job.
func TestDecisionsFollowRules(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 3).Draw(t, "n")
		m := rapid.IntRange(0, 2).Draw(t, "m")
		live := rapid.IntRange(n+m, n+m+1).Draw(t, "live")
		dead := rapid.IntRange(0, 2).Draw(t, "dead")
		tasks := rapid.IntRange(0, 5).Draw(t, "tasks")
		answers := make([][]int, live) // By worker and task, from a small domain, so they collide.
		joins, takes := make([]time.Duration, live), make([]time.Duration, live)
		for w := range live {
			answers[w] = rapid.SliceOfN(rapid.IntRange(0, 2), tasks, tasks).Draw(t, "answers")
			joins[w] = rapid.SampledFrom([]time.Duration{0, 3 * deadline}).Draw(t, "join")
			takes[w] = rapid.SampledFrom([]time.Duration{0, deadline / 2, 2 * deadline}).
				Draw(t, "work time")
		}
		late := rapid.Bool().Draw(t, "late worker")

		rapid.SyncTest(t, func(t *rapid.T) {
			s := tuplespace.New()
			ctx, cancel := context.WithCancel(context.Background())
			var wg, working sync.WaitGroup
			defer wg.Wait()
			defer cancel()
			wg.Go(func() { s.Run(ctx, time.Second) })
			hooked := map[int]srv.Decision[int]{} // What Decided reports, as it reports it.
			q := srv.Quorum[int, int]{
				N:        n,
				M:        m,
				Deadline: deadline,
				Lease:    lease,
				Decided: func(id int, d srv.Decision[int]) error {
					if _, again := hooked[id]; again {
						t.Fatalf("task %d decided twice", id)
					}
					hooked[id] = d
					return nil
				},
			}
			stopped := make(chan error, live)
			for w := range live {
				working.Go(func() {
					time.Sleep(joins[w])
					stopped <- q.Work(
						ctx,
						s,
						"job",
						fmt.Sprint("live", w),
						func(_ context.Context, j int) (int, error) {
							// Longer than the deadline, held under a renewed lease.
							time.Sleep(takes[w])
							if w == 0 { // Answers twice.
								twice := []any{"job", j, "live0", answers[0][j]}
								_ = s.Out(ctx, tuplespace.Tuple{Tag: "answer", Fields: twice})
							}
							return answers[w][j], nil
						},
					)
				})
			}
			for d := range dead {
				wg.Go(func() {
					name := fmt.Sprint("dead", d)
					mine := []any{"job", tuplespace.Any, name}
					_ = s.Out(ctx, tuplespace.Tuple{Tag: "worker", Fields: []any{"job", name}})
					_, _ = s.Take(ctx, tuplespace.Template{Tag: "assign", Fields: mine}, lease)
				})
			}
			inputs := make([]int, tasks)
			for j := range inputs {
				inputs[j] = j
				unasked := []any{"job", j, "zombie", 7}
				_ = s.Out(ctx, tuplespace.Tuple{Tag: "answer", Fields: unasked})
			}

			before := counts()
			ds, err := q.Decide(ctx, s, "job", inputs)
			counted := counts()
			for k := range counted {
				counted[k] -= before[k]
			}
			if err != nil || len(ds) != tasks {
				t.Fatalf("Decide = %d decisions, %v; want %d", len(ds), err, tasks)
			}
			for j, d := range ds {
				distinct := slices.Compact(slices.Sorted(slices.Values(d.Workers)))
				if len(d.Workers) != len(d.Answers) || len(distinct) != len(d.Workers) {
					t.Fatalf("task %d: %+v; want one answer from each of distinct workers", j, d)
				}
				for i, name := range d.Workers {
					var w int
					_, err := fmt.Sscanf(name, "live%d", &w)
					if err != nil || d.Answers[i] != answers[w][j] {
						t.Fatalf(
							"task %d: %+v counts %s's answer %d, not a working worker's own",
							j,
							d,
							name,
							d.Answers[i],
						)
					}
				}
				want, size := rule(n, m, d.Answers)
				if len(d.Answers) != size || d.Output != want {
					t.Fatalf(
						"QUORUM(%d, %d) task %d: %+v; want %d answers and output %d",
						n,
						m,
						j,
						d,
						size,
						want,
					)
				}
			}
			for j, d := range ds {
				if !reflect.DeepEqual(hooked[j], d) {
					t.Fatalf("task %d: Decided reported %+v, Decide returned %+v", j, hooked[j], d)
				}
			}
			if want := tally(n, m, ds); counted["tasks"] != int64(tasks) ||
				counted["agreed"] != want["agreed"] || counted["tiebroken"] != want["tiebroken"] ||
				counted["plurality"] != want["plurality"] ||
				counted["escalated"] != want["escalated"] ||
				counted["votes"] != want["votes"] || counted["ignored"] < int64(tasks) {
				t.Fatalf("QUORUM(%d, %d) over %d tasks counted %v; want %v, and at least one "+
					"ignored a task", n, m, tasks, counted, want)
			}
			if late {
				zero := func(context.Context, int) (int, error) { return 0, nil }
				if err := q.Work(ctx, s, "job", "late", zero); err != nil {
					t.Fatalf("a worker joining after the job: %v", err)
				}
			}
			working.Wait()
			for range live {
				if err := <-stopped; err != nil {
					t.Fatalf("a worker stopped with %v, not its pill", err)
				}
			}
		})
	})
}

// counts returns quorum's counts now.
func counts() map[string]int64 {
	c := srv.QuorumCounts
	n := func(c prometheus.Counter) int64 { return int64(testutil.ToFloat64(c)) }
	return map[string]int64{
		"tasks": n(c.Tasks), "votes": n(c.Votes), "ignored": n(c.Ignored),
		"escalated": n(c.Escalated),
		"agreed":    n(c.Decisions.WithLabelValues("agreed")),
		"tiebroken": n(c.Decisions.WithLabelValues("tiebroken")),
		"plurality": n(c.Decisions.WithLabelValues("plurality")),
	}
}

// tally returns what the counts must have counted for decisions ds. It
// counts their votes, the tasks sent to tiebreakers, and how the restated
// rule decided each one.
func tally(n, m int, ds []srv.Decision[int]) map[string]int64 {
	want := map[string]int64{}
	for _, d := range ds {
		want["votes"] += int64(len(d.Answers))
		_, first := majority(d.Answers[:n])
		switch {
		case first:
			want["agreed"]++
		case m == 0:
			want["plurality"]++
		default:
			want["escalated"]++
			if _, all := majority(d.Answers); all {
				want["tiebroken"]++
			} else {
				want["plurality"]++
			}
		}
	}
	return want
}

// rule restates the decision rule. It returns the output of QUORUM(n, m)
// from a task's answers and how many answers the decision rests on.
func rule(n, m int, answers []int) (output, size int) {
	if len(answers) < n {
		return -1, n
	}
	if a, ok := majority(answers[:n]); ok {
		return a, n
	}
	if len(answers) < n+m {
		return -1, n + m
	}
	if a, ok := majority(answers); ok {
		return a, n + m
	}
	tiebreak := answers[n:]
	if m == 0 {
		tiebreak = answers
	}
	best, most := tiebreak[0], 0
	for _, a := range tiebreak {
		if c := countOf(tiebreak, a); c > most {
			best, most = a, c
		}
	}
	return best, n + m
}

func majority(xs []int) (int, bool) {
	for _, x := range xs {
		if 2*countOf(xs, x) > len(xs) {
			return x, true
		}
	}
	return 0, false
}

func countOf(xs []int, x int) int {
	c := 0
	for _, y := range xs {
		if y == x {
			c++
		}
	}
	return c
}

// A total is the output of TestForeignWorker's job.
type total struct {
	N int `json:"n"`
}

// TestForeignWorker runs QUORUM(2, 0) with Work in process and a worker
// written from the protocol's tuples alone, over MCP. The foreign
// worker's answer has a field that a total lacks, and the two workers must
// still agree.
func TestForeignWorker(t *testing.T) {
	s := tuplespace.New()
	server := srv.New(s, nil)
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil))
	defer ts.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sp, err := client.Dial(ctx, ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer sp.Close()

	agreed := srv.QuorumCounts.Decisions.WithLabelValues("agreed")
	before := testutil.ToFloat64(agreed)
	q := srv.NewQuorum[string, total](2, 0)
	local := make(chan error, 1)
	go func() {
		four := func(context.Context, string) (total, error) { return total{4}, nil }
		local <- q.Work(ctx, s, "job", "local", four)
	}()
	foreign := make(chan error, 1)
	go func() { foreign <- work(ctx, sp, "foreign") }()

	ds, err := q.Decide(ctx, s, "job", []string{"2 + 2"})
	if err != nil || len(ds) != 1 || ds[0].Output != (total{4}) ||
		!slices.Equal(slices.Sorted(slices.Values(ds[0].Workers)), []string{"foreign", "local"}) {
		t.Errorf("Decide = %+v, %v; want 4 from foreign and local", ds, err)
	}
	if testutil.ToFloat64(agreed) != before+1 {
		t.Error("foreign and local did not agree")
	}
	if err := <-foreign; err != nil {
		t.Errorf("foreign worker = %v", err)
	}
	if err := <-local; err != nil {
		t.Errorf("local worker = %v", err)
	}
}

// work answers one assignment for worker, using only the protocol's tuples.
func work(ctx context.Context, s *client.Space, worker string) error {
	joined := tuplespace.Tuple{Tag: "worker", Fields: []any{"job", worker}}
	if err := s.Out(ctx, joined); err != nil {
		return err
	}
	number := tuplespace.Formal{Type: "number"}
	l, err := s.Take(
		ctx,
		tuplespace.Template{Tag: "assign", Fields: []any{"job", number, worker}},
		time.Minute,
	)
	if err != nil {
		return err
	}
	id := l.Tuple.Fields[1]
	task := tuplespace.Template{Tag: "task", Fields: []any{"job", id, tuplespace.Any}}
	if _, err := s.Rd(ctx, task); err != nil {
		return err
	}
	out := map[string]any{"n": 4, "why": "2 + 2"}
	answer := tuplespace.Tuple{Tag: "answer", Fields: []any{"job", id, worker, out}}
	if err := s.Out(ctx, answer); err != nil {
		return err
	}
	return s.Finish(ctx, l.ID)
}

// TestContextEndsCoordinatorAndWorker requires a coordinator with no worker
// and a worker with no assignment to wait, and to return an error that wraps
// context.Canceled once their context is cancelled.
func TestContextEndsCoordinatorAndWorker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		q := srv.NewQuorum[int, int](1, 0)
		s := tuplespace.New()
		errs := make(chan error, 2)
		go func() {
			_, err := q.Decide(ctx, s, "coordinated", []int{1})
			errs <- err
		}()
		go func() {
			errs <- q.Work(ctx, s, "worked", "w", func(context.Context, int) (int, error) {
				return 0, nil
			})
		}()
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(errs) != 0 {
			t.Fatalf("one of them returned after an hour: %v", <-errs)
		}
		cancel()
		for range 2 {
			if err := <-errs; !errors.Is(err, context.Canceled) {
				t.Errorf("after cancel, got %v, want an error that wraps context.Canceled", err)
			}
		}
	})
}
