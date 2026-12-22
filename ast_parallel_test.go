package orochi

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

// ast.AST is a type of its own in each interpreter: several of them that
// import ast, change it and compile trees at the same time do not race and do
// not see each other's changes.
func TestASTInterpretersInParallel(t *testing.T) {
	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			it, err := tryStartTestInterpreter(nil)
			if err != nil {
				errs[i] = err
				return
			}
			defer it.Close()
			errs[i] = it.Exec(context.Background(), fmt.Sprintf(`
import ast, copy, pickle
assert not hasattr(ast.AST, 'mark')
ast.AST.mark = %[1]d
ast.AST._fields = ('f%[1]d',)
for k in range(30):
    tree = ast.parse('def f(a, *b): return [a + %%d for x in b if x] in ([1, 2], {3})' %% k)
    assert tree.mark == %[1]d and ast.AST._fields == ('f%[1]d',)
    assert ast.dump(copy.deepcopy(tree)) == ast.dump(pickle.loads(pickle.dumps(tree)))
    ns = {}
    exec(compile(tree, '<t>', 'exec'), ns)
    code = ns['f'].__code__
    assert code.replace(co_linetable=code.co_linetable) == code and list(code.co_positions())
`, i))
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("interpreter %d: %v", i, err)
		}
	}
}
