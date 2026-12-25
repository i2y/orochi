package asgi_test

import (
	"github.com/i2y/orochi/asgi"
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	asgi.PanicOfHost = func(value any) {
		if value == nil {
			vm.PyErr_Clear(nil)
		}
		panic(value)
	}
}
