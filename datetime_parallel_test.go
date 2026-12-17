package orochi

import (
	"context"
	"sync"
	"testing"
)

// The interpreters share the objects in the dicts of the static types of
// _datetime (min, max, resolution, utc), its utc_timezone and its epoch:
// hashing them from several interpreters must not race on their hash
// caches, and each interpreter must see the same values.
func TestDatetimeInterpretersInParallel(t *testing.T) {
	const n = 4
	const want = "(datetime.datetime(1, 1, 1, 0, 0), datetime.timedelta(microseconds=1), " +
		"datetime.timezone(datetime.timedelta(seconds=86340)), datetime.date(9999, 12, 31), True, " +
		"(datetime.date(1, 1, 1), datetime.date(9999, 12, 31), datetime.timedelta(days=1)))"
	var wg sync.WaitGroup
	errs := make([]error, n)
	outs := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			it, err := tryStartTestInterpreter(nil)
			if err != nil {
				errs[i] = err
				return
			}
			defer it.Close()
			errs[i] = it.Exec(context.Background(), `
# The types are readied at start-up: their values are there before any import.
date_type = [c for c in object.__subclasses__() if c.__name__ == 'date' and c.__module__ == 'datetime'][0]
before = (date_type.min, date_type.max, date_type.resolution)
import datetime
for _ in range(200):
    d = {datetime.timezone.utc: 1, datetime.datetime.min: 2, datetime.timedelta.max: 3, datetime.date.max: 4,
         datetime.time.max: 5, datetime.UTC: 6}
    x = datetime.datetime.now(datetime.timezone.utc).isoformat()
    y = datetime.datetime.fromtimestamp(0, datetime.timezone.utc)
r = (datetime.datetime.min, datetime.timedelta.resolution, datetime.timezone.max, datetime.date.max,
     datetime.timezone.utc is datetime.UTC, before)
`)
			if errs[i] != nil {
				return
			}
			errs[i] = it.Run(context.Background(), func(th *Thread) error {
				v, err := th.Eval("repr(r)")
				if err != nil {
					return err
				}
				outs[i], err = th.String(v)
				return err
			})
		}(i)
	}
	wg.Wait()
	for i := range errs {
		if errs[i] != nil {
			t.Errorf("interpreter %d: %v", i, errs[i])
		} else if outs[i] != want {
			t.Errorf("interpreter %d: got %s, want %s", i, outs[i], want)
		}
	}
}
