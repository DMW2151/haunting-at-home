package srv

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// pill is the id of the assignment that ends a job for its worker.
const pill = -1

// quorumStats count what coordinators do. Each count's Help says what it
// counts.
type quorumStats struct {
	Tasks, Joined, Votes, Passes, Ignored, Withdrawn, Escalated prometheus.Counter
	Decisions                                                   *prometheus.CounterVec
}

// quorumCounts are the counts of every coordinator in this process. They
// are in [prometheus.DefaultRegisterer], which /metrics serves.
var quorumCounts = func() quorumStats {
	count := func(name, help string) prometheus.Counter {
		return promauto.NewCounter(
			prometheus.CounterOpts{
				Name: "swarm_quorum_" + name + "_total",
				Help: help,
			},
		)
	}
	return quorumStats{
		Tasks:     count("tasks", "Tasks written."),
		Joined:    count("workers_joined", "Workers joined."),
		Votes:     count("votes", "Answers counted."),
		Passes:    count("passes", "Assignments passed."),
		Ignored:   count("ignored", "Answers ignored: unasked, second or late."),
		Withdrawn: count("withdrawn", "Assignments withdrawn from quiet workers."),
		Escalated: count("escalated", "Tasks sent to their tiebreakers."),
		Decisions: promauto.NewCounterVec(
			prometheus.CounterOpts{
				Name: "swarm_quorum_decisions_total",
				Help: "Tasks decided, by how: agreed, tiebroken or plurality.",
			},
			[]string{"how"},
		),
	}
}()

// A how is how a task was decided. agreed means a strict majority of the
// first n answers decided it. tiebroken means a strict majority of all
// n + m answers decided it. plurality means neither did, and the plurality
// decided it.
type how string

const (
	undecided how = ""
	agreed    how = "agreed"
	tiebroken how = "tiebroken"
	plurality how = "plurality"
)

// tuple and match write the protocol's tuples and templates. The templates
// fix each field's JSON type, so a match's fields are read by assertion.
func tuple(tag string, fields ...any) tuplespace.Tuple {
	return tuplespace.Tuple{Tag: tag, Fields: fields}
}

func match(tag string, fields ...any) tuplespace.Template {
	return tuplespace.Template{Tag: tag, Fields: fields}
}

var str, num = tuplespace.Formal{Type: "string"}, tuplespace.Formal{Type: "number"}

// taskID reads a task's id from a number field, which must be an integer.
func taskID(v any) (int, bool) {
	f := v.(float64)
	return int(f), f == math.Trunc(f)
}

// decode reads a JSON value as a T.
func decode[T any](v any) (T, error) {
	var t T
	b, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(b, &t)
	}
	return t, err
}

// A Quorum is QUORUM(N, M) for a function from In to Out. N workers answer
// each task, and M more answer when the first N have no strict majority.
// Deadline is how long a worker may be quiet before its unclaimed
// assignments go to others. Lease is how long a worker holds an assignment
// between renewals. A zero Deadline or Lease means a minute. If Decided is
// set, it hears each decision as it is made, on Decide's goroutine. An
// error from Decided stops Decide.
type Quorum[In, Out any] struct {
	N, M            int
	Deadline, Lease time.Duration
	Decided         func(id int, d Decision[Out]) error
}

// NewQuorum returns QUORUM(n, m).
func NewQuorum[In, Out any](n, m int) Quorum[In, Out] {
	return Quorum[In, Out]{N: n, M: m}
}

// Farm returns QUORUM(1, 0), the bag of tasks of Linda and of algorithmic
// skeletons. In it, any one worker answers each task.
func Farm[In, Out any]() Quorum[In, Out] {
	return NewQuorum[In, Out](1, 0)
}

// A Decision holds a task's output and the answers it was decided from,
// with their workers, in the order they were counted.
type Decision[Out any] struct {
	Output  Out
	Workers []string
	Answers []Out
}

// Run calls [Quorum.Decide] and returns only the outputs.
func (q Quorum[In, Out]) Run(
	ctx context.Context, s tuplespace.Interface, job string, inputs []In,
) ([]Out, error) {
	ds, err := q.Decide(ctx, s, job, inputs)
	outs := make([]Out, len(ds))
	for i, d := range ds {
		outs[i] = d.Output
	}
	return outs, err
}

// Decide runs the coordinator of job. It writes a task for each input,
// assigns the tasks and tallies the answers. Once every worker has been
// told that the job is over, it returns the decisions in input order.
func (q Quorum[In, Out]) Decide(
	ctx context.Context, s tuplespace.Interface, job string, inputs []In,
) ([]Decision[Out], error) {
	if q.N < 1 || q.M < 0 || q.Deadline < 0 {
		return nil, fmt.Errorf("quorum: QUORUM(%d, %d) with deadline %v: "+
			"want n >= 1, m >= 0 and a deadline >= 0", q.N, q.M, q.Deadline)
	}
	for i, in := range inputs {
		if err := s.Out(ctx, tuple("task", job, i, in)); err != nil {
			return nil, err
		}
	}
	quorumCounts.Tasks.Add(float64(len(inputs)))
	co := &coordinator[Out]{
		s: s, job: job, n: q.N, m: q.M, left: len(inputs), decided: q.Decided,
		tallies: make([]*tally[Out], len(inputs)), queue: make([]int, len(inputs)),
		load: make(map[string]int), seen: make(map[string]time.Time),
		suspect: make(map[string]bool),
	}
	for i := range inputs {
		co.tallies[i] = &tally[Out]{
			assigned: make(map[string]time.Time), answered: make(map[string]bool),
		}
		co.queue[i] = i
	}
	if err := co.watch(ctx, cmp.Or(q.Deadline, time.Minute)); err != nil {
		return nil, err
	}
	if err := co.end(ctx); err != nil {
		return nil, err
	}
	ds := make([]Decision[Out], len(inputs))
	for i, t := range co.tallies {
		ds[i] = t.decision()
	}
	return ds, nil
}

// Work runs the worker name of job. The worker joins and then takes its
// assignments one at a time. It renews each assignment while f runs and
// answers with f's output. Work returns nil at the worker's pill, or if the
// job is over when the worker joins. If f fails or a task does not decode,
// Work releases the assignment and returns the error.
func (q Quorum[In, Out]) Work(
	ctx context.Context, s tuplespace.Interface, job, name string,
	f func(context.Context, In) (Out, error),
) error {
	if err := s.Out(ctx, tuple("worker", job, name)); err != nil {
		return err
	}
	// The coordinator writes done before it stops watching for workers.
	if _, over, err := s.Rdp(ctx, match("done", job)); err != nil || over {
		return err
	}
	lease := cmp.Or(q.Lease, time.Minute)
	mine := match("assign", job, num, name)
	for {
		l, err := s.Take(ctx, mine, lease)
		if err != nil {
			return err
		}
		id, ok := taskID(l.Tuple.Fields[1])
		if !ok {
			err := fmt.Errorf("quorum: assignment %v names no task", l.Tuple)
			return errors.Join(err, release(ctx, s, l.ID))
		}
		if id == pill {
			return finish(ctx, s, l.ID)
		}
		t, err := s.Rd(ctx, match("task", job, id, tuplespace.Any))
		if err != nil {
			return errors.Join(err, release(ctx, s, l.ID))
		}
		in, err := decode[In](t.Fields[2])
		if err != nil {
			return errors.Join(err, release(ctx, s, l.ID))
		}
		out, err := tuplespace.Renewing(ctx, s, l.ID, lease, func() (Out, error) {
			return f(ctx, in)
		})
		if err != nil {
			return errors.Join(err, release(ctx, s, l.ID))
		}
		if err := s.Out(ctx, tuple("answer", job, id, name, out)); err != nil {
			return errors.Join(err, release(ctx, s, l.ID))
		}
		if err := finish(ctx, s, l.ID); err != nil {
			return err
		}
	}
}

// Workers runs k workers of job, named prefix-0 to prefix-(k-1). Each
// worker passes its name to f. The first worker to fail stops the others,
// and Workers returns its error once all have returned.
func (q Quorum[In, Out]) Workers(
	ctx context.Context, s tuplespace.Interface, job, prefix string, k int,
	f func(ctx context.Context, worker string, in In) (Out, error),
) error {
	g, ctx := errgroup.WithContext(ctx)
	for i := range k {
		name := fmt.Sprintf("%s-%d", prefix, i)
		g.Go(func() error {
			return q.Work(ctx, s, job, name, func(ctx context.Context, in In) (Out, error) {
				return f(ctx, name, in)
			})
		})
	}
	return g.Wait()
}

// release returns an assignment, even if ctx is done. If the lease has
// lapsed, the assignment has already returned.
func release(ctx context.Context, s tuplespace.Interface, id string) error {
	err := s.Release(context.WithoutCancel(ctx), id)
	if err != nil && !errors.Is(err, tuplespace.ErrUnknownLease) {
		return err
	}
	return nil
}

// finish ends a lease. A lapsed lease is no error, because the
// coordinator ignores the late answer.
func finish(ctx context.Context, s tuplespace.Interface, id string) error {
	if err := s.Finish(ctx, id); err != nil && !errors.Is(err, tuplespace.ErrUnknownLease) {
		return err
	}
	return nil
}

// A coordinator is Decide's state. left counts the undecided tasks. queue
// holds them, oldest first, until fill drops them. roster lists the
// workers in the order they joined. load counts each worker's open
// assignments, and a worker with none is free. seen records when each
// worker last joined or answered. suspect marks the workers withdrawn from
// since they last answered.
type coordinator[Out any] struct {
	s       tuplespace.Interface
	job     string
	n, m    int
	left    int
	tallies []*tally[Out]
	queue   []int
	roster  []string
	load    map[string]int
	seen    map[string]time.Time
	suspect map[string]bool
	decided func(id int, d Decision[Out]) error
}

// A tally is one task's answers. assigned records when each open
// assignment was made, by worker. answered marks the workers that answered
// or passed. workers, answers and outs describe the counted answers. They
// hold who gave each answer, its canonical JSON and its value. winner is
// the index of the decided answer.
type tally[Out any] struct {
	assigned map[string]time.Time
	answered map[string]bool
	workers  []string
	answers  []json.RawMessage
	outs     []Out
	winner   int
	done     bool
}

// watch learns workers and tallies answers until every task is decided.
// Linda waits on one template at a time, so one goroutine waits on each
// template and hands what it removes to the loop.
func (co *coordinator[Out]) watch(ctx context.Context, deadline time.Duration) (err error) {
	if co.left == 0 {
		return nil
	}
	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	events := make(chan tuplespace.Tuple)
	templates := []tuplespace.Template{
		match("worker", co.job, str), match("answer", co.job, num, str, tuplespace.Any),
	}
	failed, lost := make(chan error, len(templates)), make(chan error, len(templates))
	var watchers sync.WaitGroup
	defer func() {
		cancel()
		watchers.Wait()
		close(lost)
		for e := range lost {
			err = errors.Join(err, e)
		}
	}()
	for _, tmpl := range templates {
		watchers.Go(func() {
			for {
				t, err := co.s.In(ctx, tmpl)
				if err != nil {
					failed <- err
					return
				}
				select {
				case events <- t:
				case <-ctx.Done():
					// end pills the workers left in the space, so put it back
					// for end to find.
					if t.Tag == "worker" {
						if err := co.s.Out(context.WithoutCancel(parent), t); err != nil {
							lost <- err
						}
					}
					failed <- ctx.Err()
					return
				}
			}
		})
	}
	tick := time.NewTicker(max(deadline/4, time.Millisecond))
	defer tick.Stop()
	for co.left > 0 {
		var err error
		select {
		case t := <-events:
			err = co.handle(ctx, t)
		case <-tick.C:
			err = co.withdraw(ctx, deadline)
		case err = <-failed:
		}
		if err == nil {
			err = co.fill(ctx) // Whatever happened may have freed a worker or a task.
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// handle acts on a worker or an answer, and ignores a malformed one.
func (co *coordinator[Out]) handle(ctx context.Context, t tuplespace.Tuple) error {
	if t.Tag == "worker" {
		w := t.Fields[1].(string)
		co.seen[w] = time.Now()
		if !slices.Contains(co.roster, w) { // Joining again shows the worker is there.
			co.roster = append(co.roster, w)
			quorumCounts.Joined.Inc()
		}
	} else if id, ok := taskID(t.Fields[1]); ok {
		return co.answer(ctx, id, t.Fields[2].(string), t.Fields[3])
	}
	return nil
}

// answer counts output if w holds an open assignment of task id. Any
// answer shows that w is there.
func (co *coordinator[Out]) answer(ctx context.Context, id int, w string, output any) error {
	if slices.Contains(co.roster, w) {
		co.seen[w], co.suspect[w] = time.Now(), false
	}
	if id < 0 || id >= len(co.tallies) {
		quorumCounts.Ignored.Inc()
		return nil
	}
	t := co.tallies[id]
	if _, open := t.assigned[w]; t.done || !open {
		quorumCounts.Ignored.Inc() // Unasked, second or late.
		return nil
	}
	delete(t.assigned, w)
	co.load[w]--
	t.answered[w] = true
	raw, out, ok := asOut[Out](output)
	if !ok {
		quorumCounts.Passes.Inc()
		return nil
	}
	quorumCounts.Votes.Inc()
	t.workers, t.answers = append(t.workers, w), append(t.answers, raw)
	t.outs = append(t.outs, out)
	if i, h := decision(co.n, co.m, t.answers); h != undecided {
		quorumCounts.Decisions.WithLabelValues(string(h)).Inc()
		return co.decide(ctx, id, i)
	}
	if len(t.answers) == co.n {
		quorumCounts.Escalated.Inc()
	}
	return nil
}

// asOut returns output as an Out, with that Out's JSON for votes to
// compare. It returns false if output is not an Out, which makes the
// answer a pass.
func asOut[Out any](output any) (json.RawMessage, Out, bool) {
	out, err := decode[Out](output)
	if err != nil {
		return nil, out, false
	}
	raw, err := json.Marshal(out)
	return raw, out, err == nil
}

// decision returns the index of a task's decided answer and how the
// answers so far, in the order counted, decide it. A plurality counts the
// tiebreakers, or all the answers if m is 0.
func decision(n, m int, answers []json.RawMessage) (int, how) {
	switch len(answers) {
	case n:
		i, majority := vote(answers)
		switch {
		case majority:
			return i, agreed
		case m == 0:
			return i, plurality
		}
	case n + m:
		if i, majority := vote(answers); majority {
			return i, tiebroken
		}
		i, _ := vote(answers[n:])
		return n + i, plurality
	}
	return 0, undecided
}

// vote returns the index of the earliest of xs's most common outputs, and
// whether it is a strict majority. xs is not empty.
func vote(xs []json.RawMessage) (int, bool) {
	best, most := 0, 0
	for i, x := range xs {
		c := 0
		for _, y := range xs {
			if string(y) == string(x) {
				c++
			}
		}
		if c > most {
			best, most = i, c
		}
	}
	return best, 2*most > len(xs)
}

// decide records task id's winner, withdraws its open assignments, and
// calls the hook if there is one.
func (co *coordinator[Out]) decide(ctx context.Context, id, winner int) error {
	t := co.tallies[id]
	t.winner, t.done = winner, true
	co.left--
	for w := range t.assigned {
		// An assignment that Inp cannot find is leased, and its answer will
		// be ignored.
		if _, _, err := co.s.Inp(ctx, match("assign", co.job, id, w)); err != nil {
			return err
		}
		co.load[w]--
	}
	clear(t.assigned)
	if co.decided == nil {
		return nil
	}
	return co.decided(id, t.decision())
}

// decision returns a decided task's output, workers and answers.
func (t *tally[Out]) decision() Decision[Out] {
	return Decision[Out]{Output: t.outs[t.winner], Workers: t.workers, Answers: t.outs}
}

// fill offers free workers the tasks that need answers, oldest first.
func (co *coordinator[Out]) fill(ctx context.Context) error {
	co.queue = slices.DeleteFunc(co.queue, func(id int) bool { return co.tallies[id].done })
	for _, id := range co.queue {
		if !slices.ContainsFunc(co.roster, func(w string) bool { return co.load[w] == 0 }) {
			return nil // No worker is free.
		}
		if err := co.assign(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// assign gives task id to as many free workers as it still needs, from
// the workers that have not answered it. It prefers workers that are not
// suspect, and it picks at random within each group. So a caller with many
// names cannot count on answering a task with all of them.
func (co *coordinator[Out]) assign(ctx context.Context, id int) error {
	t := co.tallies[id]
	var eligible []string
	for _, suspect := range []bool{false, true} {
		from := len(eligible)
		for _, w := range co.roster {
			if co.load[w] == 0 && !t.answered[w] && co.suspect[w] == suspect {
				eligible = append(eligible, w)
			}
		}
		rand.Shuffle(len(eligible)-from, func(i, j int) {
			eligible[from+i], eligible[from+j] = eligible[from+j], eligible[from+i]
		})
	}
	// n answers first, then m more if they do not decide.
	need := co.n - len(t.answers) - len(t.assigned)
	if len(t.answers) >= co.n {
		need += co.m
	}
	for _, w := range eligible[:max(0, min(need, len(eligible)))] {
		if err := co.s.Out(ctx, tuple("assign", co.job, id, w)); err != nil {
			return err
		}
		t.assigned[w] = time.Now()
		co.load[w]++
	}
	return nil
}

// withdraw takes back the unclaimed assignments of workers quiet for
// deadline and marks those workers suspect. fill then reassigns the tasks.
// An assignment that Inp does not find is leased, so a worker has it in
// hand.
func (co *coordinator[Out]) withdraw(ctx context.Context, deadline time.Duration) error {
	for _, id := range co.queue {
		t := co.tallies[id]
		if t.done {
			continue
		}
		for _, w := range slices.Sorted(maps.Keys(t.assigned)) {
			quiet := t.assigned[w] // Since the later of the assignment and the worker's last sign.
			if seen := co.seen[w]; seen.After(quiet) {
				quiet = seen
			}
			if time.Since(quiet) < deadline {
				continue
			}
			_, found, err := co.s.Inp(ctx, match("assign", co.job, id, w))
			if err != nil {
				return err
			}
			if found {
				delete(t.assigned, w)
				co.load[w]--
				co.suspect[w] = true
				quorumCounts.Withdrawn.Inc()
			}
		}
	}
	return nil
}

// end writes done and a pill for every worker. It pills the workers the
// coordinator knows first. Then it pills any worker whose tuple is still in
// the space, because that worker joined as the coordinator stopped.
func (co *coordinator[Out]) end(ctx context.Context) error {
	if err := co.s.Out(ctx, tuple("done", co.job)); err != nil {
		return err
	}
	pilled := func(w string) error {
		return co.s.Out(ctx, tuple("assign", co.job, pill, w))
	}
	for _, w := range co.roster {
		if err := pilled(w); err != nil {
			return err
		}
	}
	for {
		t, found, err := co.s.Inp(ctx, match("worker", co.job, str))
		if err != nil || !found {
			return err
		}
		if w := t.Fields[1].(string); !slices.Contains(co.roster, w) {
			if err := pilled(w); err != nil {
				return err
			}
		}
	}
}
