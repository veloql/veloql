package viewer

import (
	"bytes"
	"fmt"
	"io"
	"testing"
)

func sixteenMiB() []byte {
	var body bytes.Buffer
	body.WriteString(`{"data":{"countries":[`)
	for i := 0; body.Len() < 16<<20-200; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id":%d,"name":"Country %d","code":"C%05d","tags":["a","b\"c"],"population":%d.5,"ok":%t,"none":null}`, i, i, i, i*3, i%2 == 0)
	}
	body.WriteString(`]}}`)
	return body.Bytes()
}

func BenchmarkScanAndFormat16MiB(b *testing.B) {
	body := sixteenMiB()
	b.SetBytes(int64(len(body)))
	for i := 0; i < b.N; i++ {
		facts, _ := Scan(bytes.NewReader(body))
		Format(io.Discard, bytes.NewReader(body), facts.JSON)
	}
}
