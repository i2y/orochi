package expat

import (
	"bytes"
	"runtime"
	"testing"
)

// The names of the open elements of a namespace share one buffer.
func TestNamespaceNamesShareMemory(t *testing.T) {
	uri := bytes.Repeat([]byte("u"), 60000)
	for _, c := range []struct{ start, tag string }{{"<p:a xmlns:p=\"", "<p:a>"}, {"<a xmlns=\"", "<a>"}} {
		p := ParserCreateNS(nil, ' ')
		names := 0
		p.SetElementHandler(func(_ any, name XMLString, _ []XMLString) {
			if len(name) == len(uri)+2 {
				names++
			}
		}, nil)
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		data := append(append([]byte(c.start), uri...), "\">"...)
		data = append(data, bytes.Repeat([]byte(c.tag), 3000)...)
		if p.Parse(data, false) == XML_STATUS_ERROR {
			t.Fatal(XMLErrorString(p.GetErrorCode()))
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		if used := int64(after.HeapAlloc) - int64(before.HeapAlloc); used > 10<<20 {
			t.Errorf("%s: 3000 open elements take %d bytes", c.tag, used)
		}
		if names != 3001 {
			t.Errorf("%s: %d names", c.tag, names)
		}
		runtime.KeepAlive(p)
	}
}
