package srv

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gammazero/deque"

	"github.com/dmw2151/haunting-at-home/tuplespace"
)

//go:embed index.html
var page []byte

// keep is how many of the latest changes a viewer keeps. A page polls
// three times a second, so it keeps up with a space that changes a few
// thousand times a second.
const keep = 4096

// A change is a [tuplespace.Change] as /changes serves it.
type change struct {
	Seq      int              `json:"seq"`
	At       int64            `json:"at"`
	Op       string           `json:"op"`
	Tuple    tuplespace.Tuple `json:"tuple"`
	Lease    string           `json:"lease,omitempty"`
	Redacted bool             `json:"redacted,omitempty"`
}

// A viewer keeps a space's latest changes, numbered from 1, and shows them
// under policy if there is one.
type viewer struct {
	policy *tuplespace.Policy
	mu     sync.Mutex
	seq    int
	log    deque.Deque[change]
}

// newViewer observes space and serves the page at / and its changes at
// /changes, under policy if it is not nil.
func newViewer(space *tuplespace.Space, policy *tuplespace.Policy) http.Handler {
	v := &viewer{policy: policy}
	space.Observe(v.record)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /changes", v.changes)
	return mux
}

func (v *viewer) record(c tuplespace.Change) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.log.Len() == keep {
		v.log.PopFront()
	}
	v.seq++
	v.log.PushBack(change{
		Seq:   v.seq,
		At:    time.Now().UnixMilli(),
		Op:    c.Op.String(),
		Tuple: c.Tuple,
		Lease: c.Lease,
	})
}

// changes serves the changes after ?after=n, or the last ?tail=n.
func (v *viewer) changes(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	// Not nil, so that no changes are served as [] and not as null.
	cs := v.log.AppendToSlice([]change{})
	v.mu.Unlock()
	q := r.URL.Query()
	after, _ := strconv.Atoi(q.Get("after"))
	i := slices.IndexFunc(cs, func(c change) bool { return c.Seq > after })
	if tail, err := strconv.Atoi(q.Get("tail")); err == nil {
		i = len(cs) - min(max(tail, 0), len(cs))
	} else if i < 0 {
		i = len(cs)
	}
	cs = cs[i:]
	if v.policy != nil {
		ctx, err := v.policy.Admit(r.Context(), q.Get("token"), "")
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		c, _ := tuplespace.CallerOf(ctx)
		for i, ch := range cs {
			if !c.Allows(tuplespace.OpRd, tuplespace.Template(ch.Tuple)) {
				cs[i].Tuple, cs[i].Redacted = tuplespace.Tuple{Tag: ch.Tuple.Tag}, true
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(cs)
}
