package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"syscall"
	"time"

	"golang.org/x/text/unicode/norm"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// question is what a worker asks of each story.
const question = "Is this story about ghouls, ghosts, goblins, cryptids, hauntings, " +
	"or otherwise supernatural anomalies?"

// modelName begins a worker's name in a space that gives it none.
const modelName = "h2o-lightning-4b"

// A model is h2o-lightning-4b, a decision model that llama.cpp's
// llama-server serves at url. It answers a yes-or-no question about a
// story with the probability of yes, in one forward pass. Each ask may take
// timeout.
type model struct {
	url     string
	timeout time.Duration
}

// wait reports whether llama-server serves the model before ctx is done, so
// no story is judged before the model is loaded.
func (m model) wait(ctx context.Context) bool {
	for logged := false; ; logged = true {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.url+"/health", nil)
		if err != nil {
			return false
		}
		if resp, err := httpClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return true
			}
		}
		if !logged {
			log.Printf("waiting for llama-server at %s", m.url)
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return false
		}
	}
}

// judge returns the model's verdict on text. The verdict is 1 if the text
// is supernatural and 0 if it is not. It is -1 if the model answers out of
// form or fails three times. While llama-server refuses connections, as it
// does when it restarts, judge waits.
func (m model) judge(ctx context.Context, text string) (float64, error) {
	for fails := 0; ; {
		p, err := m.ask(ctx, text)
		if err == nil || ctx.Err() != nil {
			return p, err
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			if fails++; fails == 3 {
				log.Printf("cannot judge a story: %v", err)
				return -1, nil
			}
		}
		select {
		case <-time.After(5 * time.Second):
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

// A decision is llama-server's reply from /v1/systemone. It holds an
// answer to each question, by name.
type decision struct {
	Answers map[string]answer `json:"answers"`
}

// An answer is the probability of yes to a yes-or-no question. It is nil
// if the model gave none.
type answer struct {
	Noul *float64 `json:"noul"`
}

// ask asks the model for its verdict once and gives it m.timeout. The
// verdict is yes if the probability of yes is at least a half.
func (m model) ask(ctx context.Context, text string) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{
		// llama.cpp tokenizes the text as sent, and the model expects NFC.
		"state": map[string]string{"story": norm.NFC.String(text)},
		"questions": map[string]any{
			"supernatural": map[string]string{"type": "noul", "instructions": question},
		},
	})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		m.url+"/v1/systemone",
		bytes.NewReader(body),
	)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("llama-server: %s", resp.Status)
	}
	var d decision
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return -1, nil // Out of form.
	}
	switch p := d.Answers["supernatural"].Noul; {
	case p == nil:
		return -1, nil
	case *p >= 0.5:
		return 1, nil
	}
	return 0, nil
}

// work runs the archive's worker name. The worker joins each batch and
// answers its stories with m's verdicts until ctx is done or a call fails.
func work(ctx context.Context, s tuplespace.Interface, m model, name string) error {
	str := tuplespace.Formal{Type: "string"}
	last := ""
	for {
		b, err := s.Rd(ctx, match("batch", str))
		if err != nil {
			return err
		}
		job := b.Fields[0].(string)
		if job == last { // Finished here; the coordinator is still clearing it.
			select {
			case <-time.After(time.Second):
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		last = job
		judge := func(ctx context.Context, st story) (float64, error) {
			return m.judge(ctx, st.Text)
		}
		err = srv.Quorum[story, float64]{}.Work(ctx, s, job, name, judge)
		if err != nil {
			return err
		}
	}
}
