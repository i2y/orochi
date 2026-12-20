# Interpreters in parallel

CPython runs one Python thread at a time per interpreter, because of its global interpreter lock (GIL). orochi has the same rule, with one difference that matters: **every interpreter has its own lock**. Interpreters that you open in one Go program run truly in parallel, each on its own goroutine.

## Run work on many cores

```go
jobs := []string{
	"sum(range(10_000_000))",
	"max(range(5_000_000))",
	"sum(i * i for i in range(3_000_000))",
}
results := make([]int64, len(jobs))

var wg sync.WaitGroup
for i, job := range jobs {
	wg.Go(func() {
		interp, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
		if err != nil {
			log.Fatal(err)
		}
		defer interp.Close()

		err = interp.Run(ctx, func(t *orochi.Thread) error {
			obj, err := t.Eval(job)
			if err != nil {
				return err
			}
			results[i], err = t.Int(obj)
			return err
		})
		if err != nil {
			log.Fatal(err)
		}
	})
}
wg.Wait()
```

## How well it scales

Each interpreter here runs a CPU-bound loop on its own goroutine, and the work done is counted against one interpreter:

![Throughput against the number of interpreters: 1.94 with two, 3.51 with four, 7.00 with eight; separate processes 1.97, 3.67 and 7.23](../images/parallel-light.svg#only-light)
![Throughput against the number of interpreters: 1.94 with two, 3.51 with four, 7.00 with eight; separate processes 1.97, 3.67 and 7.23](../images/parallel-dark.svg#only-dark)

| Interpreters | In one process | In separate processes |
|---:|---:|---:|
| 2 | 1.94× | 1.97× |
| 4 | 3.51× | 3.67× |
| 8 | 7.00× | 7.23× |

Sharing one process costs eight interpreters about 4% against eight separate processes. You keep the convenience of one process: shared Go data and no inter-process communication.

## Tips

- **Reuse interpreters.** Making one and closing it takes about 10 ms. For many short jobs, keep a pool of interpreters and give each job to a free one. Open a new interpreter when a job must not see what the previous ones left behind.
- **One goroutine per interpreter at a time.** Calls on one interpreter take turns on its lock. Parallelism comes from having several interpreters.
- **Threads inside one interpreter** work as in CPython. `threading` works, and the threads take turns on that interpreter's lock. They help with waiting (network, disk), not with computing.
- **Release the lock while Go waits.** A host function that blocks should call [`t.Detach`](go-python.md#go-code-that-blocks), so that the interpreter's other threads can run.
- **Shared process state.** The working directory, the process environment, signals and Go's heap belong to the whole process. The [Go API reference](../go-api.md#process-wide-state) lists them.

## From Python code

Python code can start interpreters too, with the standard library of Python 3.14 ([PEP 734](https://peps.python.org/pep-0734/)). Each one has its own lock, so they run in parallel, like the interpreters that you open from Go.

The easiest way is `InterpreterPoolExecutor`, which you use like `ThreadPoolExecutor`:

```python
from concurrent.futures import InterpreterPoolExecutor

def count_primes(limit):
    count = 0
    for n in range(2, limit):
        if all(n % d for d in range(2, int(n ** 0.5) + 1)):
            count += 1
    return count

if __name__ == "__main__":
    with InterpreterPoolExecutor(max_workers=4) as pool:
        print(list(pool.map(count_primes, [100_000] * 4)))
```

For finer control, `concurrent.interpreters` makes an interpreter, runs code in it, and passes data through queues:

```python
from concurrent import interpreters

interp = interpreters.create()
interp.exec("print('hello from another interpreter')")

queue = interpreters.create_queue()
interp.prepare_main(queue=queue)
interp.exec("queue.put(sum(range(1_000_000)))")
print(queue.get())  # 499999500000

interp.close()
```

The limits that you set from Go hold inside these interpreters too: the [sandbox](safety.md), the step budget, the cancellation of the Run, the memory limit and the audit hook.

!!! note "Not there yet"
    - The module `_interpchannels`, the channels between interpreters that CPython's own tests use. `concurrent.interpreters` works without it.
    - Modules that your Go program defines (`Options.Modules`) cannot be imported in these interpreters, as CPython's single-phase extension modules cannot.
    - An interpreter that the code drops without `close()` ends when Go's garbage collector reaches it, not at once.
