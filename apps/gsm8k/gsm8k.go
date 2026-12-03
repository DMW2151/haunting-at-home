package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ollama/ollama/api"
	"golang.org/x/sync/errgroup"

	"github.com/dmw2151/haunting-at-home/srv"
	"github.com/dmw2151/haunting-at-home/tuplespace"
)

// testSet is GSM8K's test split, one problem a line. It is under the MIT
// license in data/LICENSE.
//
//go:embed data/test.jsonl
var testSet []byte

// A problem is a GSM8K test question and its reference solution, which
// ends with "#### " and the answer.
type problem struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// problems returns the first n problems of the test set, or all of them.
func problems(n int) ([]problem, error) {
	var ps []problem
	sc := bufio.NewScanner(bytes.NewReader(testSet))
	for len(ps) < n && sc.Scan() {
		var p problem
		if err := json.Unmarshal(sc.Bytes(), &p); err != nil {
			return nil, fmt.Errorf("gsm8k: problem %d: %w", len(ps), err)
		}
		ps = append(ps, p)
	}
	return ps, sc.Err()
}

var (
	marker = regexp.MustCompile(`(?i)####|answer:`)
	number = regexp.MustCompile(`-?\$?\d[\d,]*(?:\.\d+)?`)
)

// answer returns the number a solution ends with. That is the first
// number after its last "####" or "Answer:". If it has neither, it is the
// solution's last number.
func answer(s string) (float64, bool) {
	if m := marker.FindAllStringIndex(s, -1); m != nil {
		return parse(number.FindString(s[m[len(m)-1][1]:]))
	}
	all := number.FindAllString(s, -1)
	if all == nil {
		return 0, false
	}
	return parse(all[len(all)-1])
}

func parse(n string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.NewReplacer(",", "", "$", "").Replace(n), 64)
	return f, err == nil
}

// A model is a language model that Ollama serves. Ollama answers
// OLLAMA_NUM_PARALLEL requests at once, one by default, and queues the
// rest. If heard is not nil, it hears each answer as a worker gives it.
type model struct {
	name        string
	ollama      *api.Client
	temperature float64
	heard       func(worker string, j int, out string)
}

// newModel returns the model name that Ollama serves at rawURL. Each
// request gets five minutes, which include its wait in Ollama's queue.
func newModel(rawURL, name string, temperature float64) (*model, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	return &model{
		name:        name,
		ollama:      api.NewClient(u, &http.Client{Timeout: 5 * time.Minute}),
		temperature: temperature,
	}, nil
}

const instructions = `Solve the math problem. Think step by step, ` +
	`then end with a line "Answer: N", where N is the final number.`

// solve returns the model's solution to question, sampled with seed.
func (m *model) solve(ctx context.Context, question string, seed int) (string, error) {
	req := &api.ChatRequest{
		Model:  m.name,
		Stream: new(false),
		Options: map[string]any{
			"temperature": m.temperature,
			"seed":        seed,
			"num_predict": 512,
		},
		Messages: []api.Message{
			{
				Role:    "system",
				Content: instructions,
			},
			{
				Role:    "user",
				Content: question,
			},
		},
	}
	var sol string
	err := m.ollama.Chat(ctx, req, func(r api.ChatResponse) error {
		sol = r.Message.Content
		return nil
	})
	return sol, err
}

// An attempt is a task's input. It holds a problem's index, which seeds
// the worker, and the problem's question.
type attempt struct {
	Problem  int    `json:"problem"`
	Question string `json:"question"`
}

// seed is the seed of the worker named name for problem j.
func seed(name string, j int) int {
	h := fnv.New32a()
	h.Write([]byte(name))
	return int(h.Sum32())*1_000_003 + j
}

// format writes an answer as a task's output. The output is the number, or
// "" if there is none.
func format(v float64, ok bool) string {
	if !ok {
		return ""
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

// job is the eval's job name in its space.
const job = "gsm8k"

// work runs workers workers of q on s, named prefix-0, prefix-1 and so
// on. Each asks lm with its own seed until it takes its pill. work returns
// the first error.
func work(
	ctx context.Context, s tuplespace.Interface, lm *model, q srv.Quorum[attempt, string],
	prefix string, workers int,
) error {
	ask := func(ctx context.Context, name string, a attempt) (string, error) {
		sol, err := lm.solve(ctx, a.Question, seed(name, a.Problem))
		if err != nil {
			return "", err
		}
		out := format(answer(sol))
		if lm.heard != nil {
			lm.heard(name, a.Problem, out)
		}
		return out, nil
	}
	return q.Workers(ctx, s, job, prefix, workers, ask)
}

// A tally is a run's outcome. It counts how many outputs are right and how
// many first counted answers are right, which is one worker alone. It also
// counts how many tasks the first n answers decided.
type tally struct {
	Problems, Right, FirstRight, Agreed int
}

// eval runs the coordinator. It runs q over ps on s with workers local
// workers that ask lm, beside any workers that join s over the network.
// Then it grades the outputs.
func eval(
	ctx context.Context, s *tuplespace.Space, lm *model, ps []problem,
	q srv.Quorum[attempt, string], workers int,
) (tally, error) {
	inputs := make([]attempt, len(ps))
	for j, p := range ps {
		inputs[j] = attempt{Problem: j, Question: p.Question}
	}
	var ds []srv.Decision[string]
	err := s.Sweeping(ctx, time.Second, func(ctx context.Context) error {
		// The first to fail stops the other, which would wait for it.
		g, ctx := errgroup.WithContext(ctx)
		g.Go(func() error {
			// The names seed the samples, so a recorded run reproduces
			// only with the same names.
			if err := work(ctx, s, lm, q, "crew", workers); err != nil {
				return fmt.Errorf("gsm8k: %w", err)
			}
			return nil
		})
		g.Go(func() (err error) {
			ds, err = q.Decide(ctx, s, job, inputs)
			return err
		})
		return g.Wait()
	})
	if err != nil {
		return tally{}, err
	}
	return grade(ps, ds, q.N), nil
}

// grade makes the tally of the decisions ds of the problems ps, which
// QUORUM decided with n answers first. A problem is right if its decided
// output is the reference answer, and first right if its first counted
// answer is. It is agreed if the first n answers decided it.
func grade(ps []problem, ds []srv.Decision[string], n int) tally {
	t := tally{Problems: len(ps)}
	for j, d := range ds {
		truth := format(answer(ps[j].Answer)) // Every reference solution has one: TestAnswer.
		if d.Output == truth {
			t.Right++
		}
		if d.Answers[0] == truth {
			t.FirstRight++
		}
		if len(d.Answers) == n {
			t.Agreed++
		}
	}
	return t
}
