package asgi_test

import "github.com/i2y/orochi/internal/web/asgi"

func init() { asgi.PanicOfHost = func(value any) { panic(value) } }
