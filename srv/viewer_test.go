package srv

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dmw2151/haunting-at-home/tuplespace"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// A changesCase is a query of /changes, the number of the change before
// the first it returns, and the ops it returns.
type changesCase struct {
	query string
	after int
	ops   string
}

// TestChanges requires /changes to return the changes after a number, or
// the last n, in order, and / to serve the page.
func TestChanges(t *testing.T) {
	s := tuplespace.New()
	ts := httptest.NewServer(newViewer(s, nil))
	defer ts.Close()
	ctx := context.Background()
	_ = s.Out(ctx, tuplespace.Tuple{Tag: "task", Fields: []any{"job", 0, "2 + 2"}})
	tmpl := tuplespace.Template{Tag: "task", Fields: []any{"job", 0, tuplespace.Any}}
	l, _ := s.Take(ctx, tmpl, time.Minute)
	_ = s.Finish(ctx, l.ID)

	for _, tc := range []changesCase{
		{"after=0", 0, "out take finish"},
		{"after=1", 1, "take finish"},
		{"after=3", 3, ""},
		{"tail=2", 1, "take finish"}, // The last two.
	} {
		cs, err := changes(ts, tc.query)
		var ops []string
		for i, c := range cs {
			if c.Seq != tc.after+1+i || c.Tuple.Tag != "task" {
				t.Errorf("%s: change %d = %+v", tc.query, i, c)
			}
			ops = append(ops, c.Op)
		}
		if err != nil || strings.Join(ops, " ") != tc.ops {
			t.Errorf("%s: %q, %v; want %q", tc.query, ops, err, tc.ops)
		}
	}
	res, err := ts.Client().Get(ts.URL + "/")
	if err != nil || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/html") {
		t.Errorf("GET / = %v, %v; want the page", res, err)
	}
}

// TestRedaction requires a guest's view to show only the tags of tuples its
// policy does not let it read, and a viewer with a token to see what its role
// may read.
func TestRedaction(t *testing.T) {
	policy := tuplespace.NewPolicy(
		&tuplespace.Role{
			Name:    "guest",
			Clauses: []tuplespace.Clause{tuplespace.Allow(tuplespace.OpRd, "task", tuplespace.Any)},
		},
		&tuplespace.Role{
			Name:    "admin",
			Clauses: []tuplespace.Clause{tuplespace.Allow(tuplespace.OpAny)},
		},
	)
	// The SHA-256 of the token "test".
	if err := policy.Grant(
		"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
		"ops",
		"admin",
	); err != nil {
		t.Fatal(err)
	}
	s := tuplespace.New()
	ts := httptest.NewServer(newViewer(s, policy))
	defer ts.Close()
	_ = s.Out(context.Background(), tuplespace.Tuple{Tag: "task", Fields: []any{"2 + 2"}})
	_ = s.Out(context.Background(), tuplespace.Tuple{Tag: "answer", Fields: []any{"4"}})
	task := tuplespace.Tuple{Tag: "task", Fields: []any{"2 + 2"}}
	for query, want := range map[string][]tuplespace.Tuple{
		"after=0":            {task, {Tag: "answer"}},
		"after=0&token=test": {task, {Tag: "answer", Fields: []any{"4"}}},
	} {
		cs, err := changes(ts, query)
		var got []tuplespace.Tuple
		for _, c := range cs {
			got = append(got, c.Tuple)
			if c.Redacted != (len(c.Tuple.Fields) == 0) {
				t.Errorf("%+v: redacted %v", c, c.Redacted)
			}
		}
		if diff := cmp.Diff(want, got, cmpopts.EquateEmpty()); err != nil || diff != "" {
			t.Errorf("view?%s: %v (-want +got):\n%s", query, err, diff)
		}
	}
}

// changes gets /changes?query from ts.
func changes(ts *httptest.Server, query string) ([]change, error) {
	res, err := ts.Client().Get(ts.URL + "/changes?" + query)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var cs []change
	return cs, json.NewDecoder(res.Body).Decode(&cs)
}
