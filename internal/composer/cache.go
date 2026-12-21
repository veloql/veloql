package composer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/veloql/veloql/schema"
)

// CacheKey scopes schemas to an endpoint and its effective headers without
// storing credentials (including credentials in URL parameters) in filenames.
func canonicalEndpoint(endpoint string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("Enter an absolute HTTP or HTTPS endpoint")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Fragment = ""
	return u.String(), nil
}

// SameEndpoint reports whether two endpoints share a schema cache identity,
// ignoring headers. Spellings CacheKey treats as equal must compare equal here.
func SameEndpoint(a, b string) bool {
	if a == b {
		return true
	}
	first, err := canonicalEndpoint(a)
	if err != nil {
		return false
	}
	second, err := canonicalEndpoint(b)
	return err == nil && first == second
}
func CacheKey(endpoint string, headers http.Header) (string, error) {
	endpoint, err := canonicalEndpoint(endpoint)
	if err != nil {
		return "", err
	}
	canonical := make(http.Header)
	for name, values := range headers {
		canonical[http.CanonicalHeaderKey(name)] = values
	}
	data, _ := json.Marshal(canonical)
	sum := sha256.Sum256(append([]byte(endpoint+"\n"), data...))
	return hex.EncodeToString(sum[:]), nil
}
func LoadSchema(ctx context.Context, dir, endpoint string, headers http.Header, force bool, client schema.HTTPClient) (*schema.Schema, bool, error) {
	key, err := CacheKey(endpoint, headers)
	if err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, key+".json")
	if !force {
		if data, err := os.ReadFile(path); err == nil {
			if parsed, err := schema.Parse(data); err == nil {
				return parsed, true, nil
			}
		}
	}
	parsed, err := schema.Fetch(ctx, endpoint, &schema.Options{Headers: headers, Client: client})
	if err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, false, err
	}
	file, err := os.CreateTemp(dir, ".schema-*")
	if err != nil {
		return nil, false, err
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if _, err = file.Write(parsed.Raw); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return nil, false, err
	}
	if closeErr != nil {
		return nil, false, closeErr
	}
	if err = os.Rename(tmp, path); err != nil {
		return nil, false, err
	}
	return parsed, false, nil
}
