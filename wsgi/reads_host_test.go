package wsgi_test

import (
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/wsgi"
)

func init() {
	wsgi.PanicOfHost = func(value any) {
		if value == nil {
			vm.PyErr_Clear(nil)
		}
		panic(value)
	}
}
