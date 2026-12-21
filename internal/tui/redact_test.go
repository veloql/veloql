package tui

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// U12: secret response headers are "[redacted]" before the response is
// stored, whatever their case; other headers and the body are unchanged.
func TestStoredResponseRedactsSecretHeaders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	head := strings.Join([]string{
		"HTTP/1.1 200 OK",
		"Authorization: Bearer secret-1",
		"Content-Type: application/json",
		"Proxy-Authorization: Basic secret-2",
		"cookie: session=secret-3",
		"Set-Cookie: a=secret-4; HttpOnly",
		"Set-Cookie: b=secret-5",
		"X-API-KEY: secret-6",
		"x-auth-token: secret-7",
		"X-Authority: kept-value",
	}, "\n") + "\n"
	snapshot, err := stageResponse(dir, 1, "200 OK", head, strings.NewReader(`{"data":{"token":"body-kept"}}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"HTTP/1.1 200 OK",
		"Authorization: [redacted]",
		"Content-Type: application/json",
		"Proxy-Authorization: [redacted]",
		"cookie: [redacted]",
		"Set-Cookie: [redacted]",
		"Set-Cookie: [redacted]",
		"X-API-KEY: [redacted]",
		"x-auth-token: [redacted]",
		"X-Authority: kept-value",
	}
	if !reflect.DeepEqual(snapshot.Head, want) {
		t.Fatalf("stored head\\n%q\\nwant\\n%q", snapshot.Head, want)
	}
	data, err := os.ReadFile(snapshot.stage)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 7; i++ {
		if secret := []byte("secret-" + string(rune('0'+i))); bytes.Contains(data, secret) {
			t.Errorf("the stored response holds %s", secret)
		}
	}
	if !bytes.Contains(data, []byte("body-kept")) || !bytes.Contains(data, []byte("kept-value")) {
		t.Error("redaction changed the body or another header")
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, path := range matches {
		if b, _ := os.ReadFile(path); bytes.Contains(b, []byte("secret-")) {
			t.Errorf("%s holds a secret", filepath.Base(path))
		}
	}
}
