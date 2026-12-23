//go:build darwin || linux

package orochi

import (
	"context"
	"fmt"
	"testing"
)

// BenchmarkAsyncFunc measures an await of a function of the host that returns at
// once, and what else a program can do for it.
func BenchmarkAsyncFunc(b *testing.B) {
	for _, bench := range []struct{ name, call string }{
		{"AsyncFuncOf", "host.nothing()"},
		{"to_thread", "asyncio.to_thread(host.nothingsync)"},
		{"sleep0", "asyncio.sleep(0)"},
	} {
		for _, many := range []int{1, 100} {
			b.Run(fmt.Sprintf("%s/%d", bench.name, many), func(b *testing.B) {
				it := startTestInterpreter(b, func(o *Options) {
					o.Modules = []*Module{NewModule("host", Members{
						"nothing":     AsyncFuncOf("nothing", func() {}),
						"nothingsync": FuncOf("nothingsync", func() {}),
					})}
				})
				defer closeTestInterpreter(b, it)
				body := "for i in range(n): await " + bench.call
				if many != 1 {
					body = fmt.Sprintf("for i in range(0, n, %d): await asyncio.gather(*[%s for j in range(%d)])", many, bench.call, many)
				}
				run := func(n int) {
					src := fmt.Sprintf("import asyncio, host\nasync def main(n):\n    %s\nasyncio.run(main(%d))", body, n)
					if err := it.Exec(context.Background(), src); err != nil {
						b.Fatal(err)
					}
				}
				run(1000)
				b.ReportAllocs()
				b.ResetTimer()
				run(b.N)
			})
		}
	}
}
