package progrun

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

//go:embed reduce.py
var reducer string

type reduceRequest struct {
	Source string              `json:"source"`
	Sets   [][]json.RawMessage `json:"sets"`
}

type reduceReply struct {
	Source  string            `json:"source"`
	Edits   []json.RawMessage `json:"edits"`
	Sources []string          `json:"sources"`
}

// atOnce is how many variants of a program one binary tries.
const atOnce = 32

// Reduce makes the program of r, which failed when Run ran it with opts,
// smaller, as long as a variant fails in the same way: each round builds a
// binary of many variants (statements and expressions less), and one of
// combinations of those that still fail. It returns the result of the smallest
// one, after at most so many rounds.
func Reduce(r Result, opts Options, rounds int) (Result, error) {
	best := r
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	if r.Failure != Original {
		opts.Python = ""
	}
	if r.Failure != Hung {
		// A variant may lose the statement that ends a loop.
		opts.Timeout = min(opts.Timeout, 3*time.Second)
	}
	try := func(sources []string) ([]Result, error) {
		var programs []Program
		seen := map[string]bool{best.Src: true}
		for _, src := range sources {
			if src != "" && !seen[src] {
				seen[src] = true
				programs = append(programs, Program{fmt.Sprintf("%s_%d", r.Name, len(programs)), src})
			}
		}
		if len(programs) == 0 {
			return nil, nil
		}
		work, err := os.MkdirTemp("", "reduce-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(work)
		o := opts
		o.Work = work
		results, err := Run(programs, o)
		if err != nil {
			return nil, err
		}
		var failing []Result
		for _, x := range results {
			if x.Failure == r.Failure {
				failing = append(failing, x)
			}
		}
		return failing, nil
	}
	take := func(x Result) {
		x.Name = r.Name
		best = x
	}
	first, err := edit(reduceRequest{Source: best.Src})
	if err != nil {
		return best, err
	}
	// The formatted source has other line numbers and positions: it may not
	// fail any more.
	if failing, err := try([]string{first.Source}); err != nil {
		return best, err
	} else if len(failing) == 0 && first.Source != best.Src {
		return best, nil
	} else if len(failing) != 0 {
		take(failing[0])
	}
	offset := 0
	for round := 0; round < rounds; round++ {
		reply, err := edit(reduceRequest{Source: best.Src})
		if err != nil {
			return best, err
		}
		if offset >= len(reply.Edits) {
			break
		}
		some := reply.Edits[offset:min(len(reply.Edits), offset+atOnce)]
		var sets [][]json.RawMessage
		for _, e := range some {
			sets = append(sets, []json.RawMessage{e})
		}
		variants, err := edit(reduceRequest{Source: best.Src, Sets: sets})
		if err != nil {
			return best, err
		}
		failing, err := try(variants.Sources)
		if err != nil {
			return best, err
		}
		fmt.Fprintf(opts.Log, "%s: round %d: %d bytes, edits %d to %d of %d, %d still fail\n", r.Name, round, len(best.Src), offset,
			offset+len(some), len(reply.Edits), len(failing))
		if len(failing) == 0 {
			offset += len(some)
			continue
		}
		var good []json.RawMessage
		for i, src := range variants.Sources {
			for _, x := range failing {
				if x.Src == src {
					good = append(good, some[i])
					break
				}
			}
		}
		if len(good) > 1 {
			sets = nil
			for step := len(good); step > 1; step = (step + 1) / 2 {
				for i := 0; i < len(good); i += step {
					sets = append(sets, good[i:min(len(good), i+step)])
				}
				if step == 2 {
					break
				}
			}
			variants, err := edit(reduceRequest{Source: best.Src, Sets: sets})
			if err != nil {
				return best, err
			}
			more, err := try(variants.Sources)
			if err != nil {
				return best, err
			}
			failing = append(failing, more...)
		}
		small := failing[0]
		for _, x := range failing {
			if len(x.Src) < len(small.Src) {
				small = x
			}
		}
		if len(small.Src) >= len(best.Src) {
			offset += len(some)
			continue
		}
		take(small)
		// The edits before offset did not help; most of them do not now.
		if offset > 0 {
			offset = max(0, offset-atOnce)
		}
	}
	return best, nil
}

// edit runs reduce.py.
func edit(request reduceRequest) (*reduceReply, error) {
	dir, err := os.MkdirTemp("", "reduce-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	data, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	in, out, script := filepath.Join(dir, "in.json"), filepath.Join(dir, "out.json"), filepath.Join(dir, "reduce.py")
	if err := os.WriteFile(in, data, 0o644); err != nil {
		return nil, err
	}
	if err := os.WriteFile(script, []byte(reducer), 0o644); err != nil {
		return nil, err
	}
	var stdout, stderr bytes.Buffer
	if status := vm.Py_BytesMain([]string{"orochi", "-s", "-S", "-B", script, in, out}, strings.NewReader(""), &stdout, &stderr); status != 0 {
		return nil, fmt.Errorf("reduce.py: exit status %d\n%s%s", status, stdout.String(), stderr.String())
	}
	data, err = os.ReadFile(out)
	if err != nil {
		return nil, err
	}
	reply := new(reduceReply)
	return reply, json.Unmarshal(data, reply)
}
