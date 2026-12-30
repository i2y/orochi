package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/i2y/orochi"
)

// The protocol: one JSON object in each line, in both directions.
//
//	client: {"id":1,"op":"open","session":"a","options":{...}}
//	        {"id":2,"op":"run","session":"a","code":"...","inputs":"JSON object","timeout":10}
//	        {"id":2,"op":"cancel"}
//	        {"op":"tool_result","call":7,"result":"JSON text"}  or  "error":"..."
//	        {"id":3,"op":"close","session":"a"}
//	runtime: {"id":1,"ok":{...}}  or  {"id":1,"error":"..."}
//	         {"call":7,"session":"a","tool":"search","args":"JSON text"}
type request struct {
	ID      int64    `json:"id"`
	Op      string   `json:"op"`
	Session string   `json:"session"`
	Options *options `json:"options"`
	Code    string   `json:"code"`
	Inputs  string   `json:"inputs"`
	Timeout float64  `json:"timeout"`
	Call    int64    `json:"call"`
	Result  string   `json:"result"`
	Error   *string  `json:"error"`
}

type options struct {
	Read         []string `json:"read"`
	Write        []string `json:"write"`
	Net          []string `json:"net"`
	Env          []string `json:"env"`
	Path         []string `json:"path"`
	MemoryMB     int64    `json:"memory_mb"`
	Timeout      float64  `json:"timeout"`
	MaxOutput    int      `json:"max_output"`
	MaxSteps     int64    `json:"max_steps"`
	MaxToolCalls int      `json:"max_tool_calls"`
	NoConfine    bool     `json:"no_confine"`
	Warm         int      `json:"warm"`
	Tools        []struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Params      []string `json:"params"`
		Async       bool     `json:"async"`
	} `json:"tools"`
}

type session struct {
	e    *orochi.Executor
	run  sync.Mutex // one run at a time, with its inputs
	mu   sync.Mutex
	name string // of the client; empty while the session waits in the pool
}

// Sessions that wait ready end after warmTime, and are at most maxWarm: a
// program may use many different settings, each of which has sessions of its own.
const (
	warmTime = 5 * time.Minute
	maxWarm  = 16
)

type waiting struct {
	ss    *session
	key   string // the JSON text of the options
	timer *time.Timer
}

type server struct {
	out     sync.Mutex
	w       *bufio.Writer
	mu      sync.Mutex
	open    map[string]*session
	warm    []*waiting // the oldest first
	filling map[string]int
	cancel  map[int64]context.CancelFunc
	calls   map[int64]chan request
	next    int64
	closed  bool
	wg      sync.WaitGroup
	exe     string
}

func (s *server) send(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"error": err.Error()})
	}
	s.out.Lock()
	defer s.out.Unlock()
	s.w.Write(b)
	s.w.WriteByte('\n')
	s.w.Flush()
}

func (s *server) reply(id int64, ok any, err error) {
	if err != nil {
		s.send(map[string]any{"id": id, "error": err.Error()})
		return
	}
	s.send(map[string]any{"id": id, "ok": ok})
}

func (s *server) callTool(ctx context.Context, ss *session, tool, args string) (string, error) {
	ch := make(chan request, 1)
	s.mu.Lock()
	s.next++
	call := s.next
	s.calls[call] = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.calls, call)
		s.mu.Unlock()
	}()
	ss.mu.Lock()
	name := ss.name
	ss.mu.Unlock()
	s.send(map[string]any{"call": call, "session": name, "tool": tool, "args": args})
	select {
	case r := <-ch:
		if r.Error != nil {
			return "", errors.New(*r.Error)
		}
		return r.Result, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (s *server) start(o *options) (*session, error) {
	ss := &session{}
	var tools []orochi.Tool
	for _, t := range o.Tools {
		tools = append(tools, orochi.Tool{Name: t.Name, Description: t.Description, Params: t.Params, Async: t.Async,
			Call: func(ctx context.Context, args string) (string, error) { return s.callTool(ctx, ss, t.Name, args) }})
	}
	confine := orochi.ConfineSandbox
	if o.NoConfine {
		confine = orochi.ConfineNone
	}
	e, err := orochi.NewExecutor(orochi.ExecOptions{
		Backend: orochi.ChildProcess, Command: []string{s.exe}, MemoryLimit: o.MemoryMB << 20,
		Path: o.Path, Env: o.Env, Tools: tools,
		Confine: confine,
		Sandbox: &orochi.Sandbox{Read: o.Read, Write: o.Write, Net: o.Net},
		Limits:  orochi.Limits{Timeout: seconds(o.Timeout), MaxOutput: o.MaxOutput, MaxSteps: o.MaxSteps, MaxToolCalls: o.MaxToolCalls},
	})
	if err != nil {
		return nil, err
	}
	ss.e = e
	return ss, nil
}

func seconds(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }

// take returns a session that waits for the options of key, or nil.
func (s *server) take(key string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, w := range s.warm {
		if w.key == key {
			w.timer.Stop()
			s.warm = slices.Delete(s.warm, i, i+1)
			return w.ss
		}
	}
	return nil
}

// drop ends a session that waits, unless it was taken.
func (s *server) drop(w *waiting) {
	s.mu.Lock()
	i := slices.Index(s.warm, w)
	if i >= 0 {
		s.warm = slices.Delete(s.warm, i, i+1)
	}
	s.mu.Unlock()
	if i >= 0 {
		w.timer.Stop()
		w.ss.e.Close()
	}
}

// fill starts sessions until o.Warm of them wait for the options of key.
func (s *server) fill(key string, o *options) {
	s.mu.Lock()
	n := min(o.Warm, maxWarm) - s.filling[key]
	for _, w := range s.warm {
		if w.key == key {
			n--
		}
	}
	if s.closed || n <= 0 {
		s.mu.Unlock()
		return
	}
	s.filling[key] += n
	s.wg.Add(n)
	s.mu.Unlock()
	for range n {
		go func() {
			defer s.wg.Done()
			ss, err := s.start(o)
			var old *waiting
			s.mu.Lock()
			if s.filling[key]--; s.filling[key] == 0 {
				delete(s.filling, key)
			}
			keep := err == nil && !s.closed
			if keep {
				w := &waiting{ss: ss, key: key}
				w.timer = time.AfterFunc(warmTime, func() { s.drop(w) })
				s.warm = append(s.warm, w)
				if len(s.warm) > maxWarm {
					old = s.warm[0]
				}
			}
			s.mu.Unlock()
			if err == nil && !keep {
				ss.e.Close()
			}
			if old != nil {
				s.drop(old)
			}
		}()
	}
}

// execute gives the code its inputs, in a run of their own so that the lines
// of the code keep their numbers, and runs it.
func (ss *session) execute(ctx context.Context, code, inputs string) (*orochi.Result, error) {
	ss.run.Lock()
	defer ss.run.Unlock()
	if inputs != "" {
		literal, err := json.Marshal(inputs) // a JSON string is a Python literal too
		if err != nil {
			return nil, err
		}
		r, err := ss.e.Execute(ctx, fmt.Sprintf("globals().update(__import__('json').loads(%s))", literal))
		if err != nil || r.Stop != orochi.StopFinished {
			return r, err
		}
	}
	return ss.e.Execute(ctx, code)
}

func (s *server) handle(r request) {
	switch r.Op {
	case "open":
		if r.Options == nil {
			r.Options = &options{}
		}
		b, _ := json.Marshal(r.Options)
		key := string(b)
		ss := s.take(key)
		if ss == nil {
			var err error
			if ss, err = s.start(r.Options); err != nil {
				s.reply(r.ID, nil, err)
				return
			}
		}
		ss.mu.Lock()
		ss.name = r.Session
		ss.mu.Unlock()
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			ss.e.Close()
			return
		}
		s.open[r.Session] = ss
		s.mu.Unlock()
		u := ss.e.Unconfined()
		if u == nil {
			u = []string{}
		}
		s.reply(r.ID, map[string]any{"unconfined": u}, nil)
		s.fill(key, r.Options)
	case "run":
		s.mu.Lock()
		ss := s.open[r.Session]
		ctx, cancel := context.WithCancel(context.Background())
		s.cancel[r.ID] = cancel
		s.mu.Unlock()
		defer func() {
			cancel()
			s.mu.Lock()
			delete(s.cancel, r.ID)
			s.mu.Unlock()
		}()
		if ss == nil {
			s.reply(r.ID, nil, errors.New("no such session"))
			return
		}
		if r.Timeout > 0 {
			var c context.CancelFunc
			ctx, c = context.WithTimeout(ctx, seconds(r.Timeout))
			defer c()
		}
		res, err := ss.execute(ctx, r.Code, r.Inputs)
		s.reply(r.ID, res, err)
	case "close":
		s.mu.Lock()
		ss := s.open[r.Session]
		delete(s.open, r.Session)
		s.mu.Unlock()
		if ss != nil {
			ss.e.Close()
		}
		s.reply(r.ID, true, nil)
	default:
		s.reply(r.ID, nil, fmt.Errorf("unknown op %q", r.Op))
	}
}

func serve(in io.Reader, out io.Writer) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "orochi:", err)
		return 1
	}
	s := &server{w: bufio.NewWriter(out), exe: exe, open: map[string]*session{},
		filling: map[string]int{}, cancel: map[int64]context.CancelFunc{}, calls: map[int64]chan request{}}
	s.send(map[string]any{"ready": orochi.Version(), "protocol": 1})
	rd := bufio.NewReaderSize(in, 1<<16)
	for {
		line, err := rd.ReadBytes('\n')
		if err != nil {
			break // the client has ended
		}
		var r request
		if err := json.Unmarshal(line, &r); err != nil {
			s.reply(0, nil, err)
			continue
		}
		switch r.Op {
		case "cancel":
			s.mu.Lock()
			if c := s.cancel[r.ID]; c != nil {
				c()
			}
			s.mu.Unlock()
		case "tool_result":
			s.mu.Lock()
			ch := s.calls[r.Call]
			delete(s.calls, r.Call)
			s.mu.Unlock()
			if ch != nil {
				ch <- r
			}
		default:
			s.wg.Add(1)
			go func() { defer s.wg.Done(); s.handle(r) }()
		}
	}
	s.mu.Lock()
	s.closed = true
	for _, c := range s.cancel {
		c()
	}
	var all []*session
	for _, ss := range s.open {
		all = append(all, ss)
	}
	for _, w := range s.warm {
		w.timer.Stop()
		all = append(all, w.ss)
	}
	s.warm = nil
	s.mu.Unlock()
	for _, ss := range all {
		s.wg.Add(1)
		go func() { defer s.wg.Done(); ss.e.Close() }()
	}
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
	}
	return 0
}
