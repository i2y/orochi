//go:build unix

// Command webspeed measures the requests per second and the latency of an
// application of FastAPI (app.py) under orochi.serve and under uvicorn on
// CPython, and prints the results as tables of Markdown.
//
//	webspeed -orochi PATH -python PATH -site DIR [-n 1,4] [-conns 64] [-time 2s] [-rounds 3]
//
// DIR has FastAPI, uvicorn and what they need. Each round runs every server
// once, in turns, a server with N interpreters beside uvicorn with N workers;
// a number in the tables is the median of the rounds. A client of -conns
// connections, each of which sends a request, waits for the answer and sends
// the next one, measures the requests per second, and one of a single
// connection the latency. The client is this program: it runs on the same
// machine as the servers and takes some of its processors.
//
// uvicorn runs with its defaults, but without its access log, which
// orochi.serve does not have by default. It takes httptools and uvloop
// instead of h11 and asyncio when DIR has them: the output says which.
package main

import (
	"bufio"
	"bytes"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed app.py
var app []byte

var (
	orochi = flag.String("orochi", "", "the orochi command")
	python = flag.String("python", "", "the CPython that runs uvicorn; without it, only orochi is measured")
	site   = flag.String("site", "", "a directory with fastapi and uvicorn")
	counts = flag.String("n", "1,4", "the numbers of interpreters and of workers")
	conns  = flag.Int("conns", 64, "the connections of the client that measures requests per second")
	span   = flag.Duration("time", 2*time.Second, "the time of a measurement")
	rounds = flag.Int("rounds", 3, "the rounds")
)

// route is what a client asks for.
type route struct{ name, request string }

const item = `{"id":1,"name":"pen","price":1.5,"tags":["office"]}`

var routes = []route{
	{"plain ASGI", "GET /plain HTTP/1.1\r\nHost: x\r\n\r\n"},
	{"FastAPI, `async def`", "GET /async/1 HTTP/1.1\r\nHost: x\r\n\r\n"},
	{"FastAPI, `def`", "GET /sync/1 HTTP/1.1\r\nHost: x\r\n\r\n"},
	{"FastAPI, `POST` of a model", "POST /items HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: " +
		strconv.Itoa(len(item)) + "\r\n\r\n" + item},
}

type server struct {
	name string
	args []string
	// workers is the number of processes that say that they are ready, or 0.
	workers int
	// Of each round, for each route; memory in MB.
	perSecond, latency [][]float64
	memory             []float64
}

func main() {
	flag.Parse()
	if err := measure(); err != nil {
		fmt.Fprintln(os.Stderr, "webspeed:", err)
		os.Exit(1)
	}
}

func measure() error {
	if *orochi == "" || *site == "" {
		return errors.New("-orochi and -site are needed")
	}
	dir, err := os.MkdirTemp("", "webspeed")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if err := os.WriteFile(filepath.Join(dir, "app.py"), app, 0o644); err != nil {
		return err
	}

	var servers []*server
	for _, n := range strings.Split(*counts, ",") {
		number, err := strconv.Atoi(n)
		if err != nil {
			return err
		}
		plural := "s"
		if number == 1 {
			plural = ""
		}
		servers = append(servers, &server{name: "orochi.serve, " + n + " interpreter" + plural,
			args: []string{*orochi, "-m", "orochi.serve", "app:app", "--port", "0", "--interpreters", n}})
		if *python != "" {
			servers = append(servers, &server{name: "uvicorn, " + n + " worker" + plural, workers: number,
				args: []string{*python, "-m", "uvicorn", "app:app", "--port", "0", "--workers", n, "--no-access-log"}})
		}
	}
	fmt.Fprintf(os.Stderr, "load before: %s\n", load())
	for round := range *rounds {
		for _, s := range servers {
			if err := s.round(dir); err != nil {
				return fmt.Errorf("%s: %w", s.name, err)
			}
			fmt.Fprintf(os.Stderr, "round %d, %s: %.0f\n", round+1, s.name, s.perSecond[round])
		}
	}
	fmt.Fprintf(os.Stderr, "load after: %s\n", load())

	fmt.Printf("%d processors; %d rounds of %v; median", runtime.NumCPU(), *rounds, *span)
	if *python != "" {
		fmt.Printf("; uvicorn: %s", describe())
	}
	fmt.Println()
	table(servers, fmt.Sprintf("Requests per second, %d connections", *conns), func(s *server) [][]float64 { return s.perSecond })
	table(servers, "Latency in µs, 1 connection", func(s *server) [][]float64 { return s.latency })
	header(servers, "Memory")
	fmt.Printf("| MB, after the load |")
	for _, s := range servers {
		fmt.Printf(" %.0f |", median(s.memory))
	}
	fmt.Println()
	return nil
}

func header(servers []*server, title string) {
	fmt.Printf("\n| %s |", title)
	for _, s := range servers {
		fmt.Printf(" %s |", s.name)
	}
	fmt.Printf("\n|---|%s\n", strings.Repeat("---:|", len(servers)))
}

func table(servers []*server, title string, of func(*server) [][]float64) {
	header(servers, title)
	for i, r := range routes {
		fmt.Printf("| %s |", r.name)
		for _, s := range servers {
			var all []float64
			for _, round := range of(s) {
				all = append(all, round[i])
			}
			fmt.Printf(" %.0f |", median(all))
		}
		fmt.Println()
	}
}

func median(all []float64) float64 {
	all = slices.Sorted(slices.Values(all))
	if n := len(all); n%2 == 0 {
		return (all[n/2-1] + all[n/2]) / 2
	}
	return all[len(all)/2]
}

// load returns the load averages of the machine.
func load() string {
	out, _ := exec.Command("uptime").Output()
	_, averages, _ := strings.Cut(string(out), "load average")
	return strings.Trim(averages, "s: \n")
}

// describe says what uvicorn runs on.
func describe() string {
	cmd := exec.Command(*python, "-c", `
import importlib.metadata as m, platform
def version(name):
    try:
        return name + " " + m.version(name)
    except m.PackageNotFoundError:
        return None
print(platform.python_implementation(), platform.python_version(), "with", ", ".join(filter(None, [
    version("uvicorn"), version("httptools") or version("h11"), version("uvloop") or "asyncio", version("fastapi"), version("pydantic-core")])))`)
	cmd.Env = environ()
	out, err := cmd.Output()
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(string(out))
}

func environ() []string {
	return append(os.Environ(), "PYTHONPATH="+*site, "PYTHONDONTWRITEBYTECODE=1")
}

var address = regexp.MustCompile(`http://(127\.0\.0\.1:\d+)`)

// round starts s, measures each route and stops it.
func (s *server) round(dir string) error {
	cmd := exec.Command(s.args[0], s.args[1:]...)
	cmd.Dir, cmd.Env = dir, environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // with its workers
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var text bytes.Buffer
	ended := make(chan struct{})
	ready := make(chan string, 1)
	go func() {
		defer close(ended)
		lines, addr, started := bufio.NewScanner(stderr), "", 0
		for lines.Scan() {
			text.WriteString(lines.Text() + "\n")
			if m := address.FindStringSubmatch(lines.Text()); m != nil {
				addr = m[1]
			}
			if strings.Contains(lines.Text(), "Application startup complete") {
				started++
			}
			if addr != "" && started == s.workers {
				ready <- addr
				addr = ""
			}
		}
	}()
	defer func() {
		cmd.Process.Signal(os.Interrupt)
		kill := time.AfterFunc(10*time.Second, func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
		defer kill.Stop()
		<-ended
		cmd.Wait()
	}()
	var addr string
	select {
	case addr = <-ready:
	case <-ended:
		return errors.New("it ended:\n" + text.String())
	case <-time.After(60 * time.Second):
		return errors.New("it did not start")
	}

	perSecond, latency := make([]float64, len(routes)), make([]float64, len(routes))
	for i, r := range routes {
		if _, err := ask(addr, r.request, *conns, *span/4); err != nil { // to warm up
			return fmt.Errorf("%s: %w", r.name, err)
		}
		all, err := ask(addr, r.request, *conns, *span)
		if err != nil {
			return fmt.Errorf("%s: %w", r.name, err)
		}
		perSecond[i] = float64(len(all)) / span.Seconds()
	}
	s.memory = append(s.memory, memory(cmd.Process.Pid))
	for i, r := range routes {
		all, err := ask(addr, r.request, 1, *span/2)
		if err != nil {
			return fmt.Errorf("%s: %w", r.name, err)
		}
		slices.Sort(all)
		latency[i] = float64(all[len(all)/2].Nanoseconds()) / 1000
	}
	s.perSecond, s.latency = append(s.perSecond, perSecond), append(s.latency, latency)
	return nil
}

// memory returns the resident memory of a process group in MB.
func memory(group int) float64 {
	out, _ := exec.Command("ps", "-A", "-o", "pgid=,rss=").Output()
	var sum float64
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) == 2 && f[0] == strconv.Itoa(group) {
			kb, _ := strconv.ParseFloat(f[1], 64)
			sum += kb / 1024
		}
	}
	return sum
}

// ask sends request over n connections for the time d and returns how long
// each answer took.
func ask(addr, request string, n int, d time.Duration) ([]time.Duration, error) {
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		all    []time.Duration
		failed error
	)
	end := time.Now().Add(d)
	for range n {
		wg.Go(func() {
			took, err := client(addr, []byte(request), end)
			mu.Lock()
			defer mu.Unlock()
			all = append(all, took...)
			failed = errors.Join(failed, err)
		})
	}
	wg.Wait()
	if failed == nil && len(all) == 0 {
		failed = errors.New("no answers")
	}
	return all, failed
}

func client(addr string, request []byte, end time.Time) (took []time.Duration, err error) {
	c, err := net.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	c.SetDeadline(end.Add(30 * time.Second))
	r := bufio.NewReaderSize(c, 16<<10)
	for start := time.Now(); start.Before(end); {
		if _, err := c.Write(request); err != nil {
			return took, err
		}
		if err := answer(r); err != nil {
			return took, err
		}
		now := time.Now()
		took = append(took, now.Sub(start))
		start = now
	}
	return took, nil
}

// answer reads a response, which has a Content-Length.
func answer(r *bufio.Reader) error {
	line, err := r.ReadSlice('\n')
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(line, []byte("HTTP/1.1 200")) {
		return fmt.Errorf("got %q", line)
	}
	size := -1
	for {
		if line, err = r.ReadSlice('\n'); err != nil {
			return err
		}
		if len(line) == 2 {
			break
		}
		if name, value, _ := bytes.Cut(line, []byte(":")); bytes.EqualFold(name, []byte("content-length")) {
			if size, err = strconv.Atoi(string(bytes.TrimSpace(value))); err != nil {
				return err
			}
		}
	}
	if size < 0 {
		return errors.New("a response without a Content-Length")
	}
	_, err = io.CopyN(io.Discard, r, int64(size))
	return err
}
