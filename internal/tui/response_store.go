package tui

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/veloql/veloql/internal/viewer"
)

// A tab keeps its latest response in one file:
// response.bin is a line of JSON metadata, then the body as the Response
// buffer shows it (internal/viewer). A send streams the body to a temporary
// file, reads it once for its facts, writes the stage file beside
// response.bin, and commits by renaming the stage over it.
const responseFile = "response.bin"

// legacyResponseFiles are what earlier versions stored. They are regenerable
// by sending again, so the first commit of response.bin deletes them; the
// request documents beside them are never touched.
var legacyResponseFiles = []string{"response-generations", "response-manifest.json", "response.json", "response.http"}

// responseSnapshot is response.bin's metadata line.
type responseSnapshot struct {
	Version       int           `json:"version"`
	ID            string        `json:"id"`
	Generation    uint64        `json:"generation"`
	Status        string        `json:"status"`
	Head          []string      `json:"head,omitempty"` // status and header lines
	Completed     time.Time     `json:"completed"`
	Duration      time.Duration `json:"duration_ns"`
	BodyBytes     int64         `json:"body_bytes"`
	GraphQLErrors bool          `json:"graphql_errors,omitempty"`
	// GraphQLErrorCount is the top-level errors array's length; a
	// snapshot saved before it has only GraphQLErrors.
	GraphQLErrorCount int `json:"graphql_error_count,omitempty"`
	// Raw is set when the body is not JSON and is stored as received.
	Raw bool `json:"raw,omitempty"`
	// stage is the staged file until the commit renames it.
	stage string
}

// source is the file holding the snapshot: its stage, or response.bin.
func (s responseSnapshot) source(root string) string {
	if s.stage != "" {
		return s.stage
	}
	return filepath.Join(root, responseFile)
}

// bufferName is the name of the snapshot's Neovim buffer, in the canonical
// tab directory as Neovim names files. Each response has its own buffer, so a
// new one never replaces the text of a buffer on screen.
func (s responseSnapshot) bufferName(root string) string {
	return responseBufferName(root, s.ID)
}

// responseBufferName is the buffer name for response id; with no id, the
// empty buffer the pane shows before any response.
func responseBufferName(root, id string) string {
	if id == "" {
		id = "none"
	}
	return filepath.Join(canonicalDocumentPath(root), responseFile+"."+id)
}

func validResponseID(id string) bool {
	return id != "" && filepath.Base(id) == id && id != "." && id != ".." && !strings.ContainsAny(id, `/\`)
}

// secretHeaders are the response headers whose values are never stored
// , by lower-case name.
var secretHeaders = map[string]bool{"authorization": true, "proxy-authorization": true, "cookie": true, "set-cookie": true, "x-api-key": true, "x-auth-token": true}

// redactHead replaces each secret header's value with "[redacted]". The first
// line is the status line.
func redactHead(lines []string) []string {
	for i := 1; i < len(lines); i++ {
		if name, _, ok := strings.Cut(lines[i], ":"); ok && secretHeaders[strings.ToLower(strings.TrimSpace(name))] {
			lines[i] = name + ": [redacted]"
		}
	}
	return lines
}

// stageResponse streams body into the stage file of a new snapshot. started
// is when the request began; the duration includes reading the body.
func stageResponse(root string, generation uint64, status, head string, body io.Reader, started time.Time) (*responseSnapshot, error) {
	id, err := duplicateID()
	if err != nil {
		return nil, err
	}
	received := filepath.Join(root, responseFile+"."+id+".body")
	in, err := os.OpenFile(received, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer os.Remove(received)
	defer in.Close()
	n, err := io.Copy(in, body)
	if err != nil {
		return nil, err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	facts, err := viewer.Scan(in)
	if err != nil {
		return nil, err
	}
	snapshot := &responseSnapshot{Version: 1, ID: id, Generation: generation, Status: status,
		Head: redactHead(strings.Split(strings.TrimSuffix(head, "\n"), "\n")), Completed: time.Now().UTC(),
		Duration: time.Since(started), BodyBytes: n, GraphQLErrors: facts.GraphQLErrors, GraphQLErrorCount: facts.ErrorCount, Raw: !facts.JSON}
	meta, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	stage := filepath.Join(root, responseFile+"."+id+".tmp")
	out, err := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	err = func() error {
		if _, err := out.Write(append(meta, '\n')); err != nil {
			return err
		}
		if _, err := in.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return viewer.Format(out, in, facts.JSON)
	}()
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(stage)
		return nil, err
	}
	snapshot.stage = stage
	return snapshot, nil
}

// readResponseMeta reads the metadata line of a response file.
func readResponseMeta(path string) (*responseSnapshot, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	line, err := bufio.NewReaderSize(file, 4096).ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		// Headers rarely exceed a page; read the whole line when they do.
		if _, err = file.Seek(0, io.SeekStart); err == nil {
			line, err = bufio.NewReader(io.LimitReader(file, 1<<20)).ReadBytes('\n')
		}
	}
	if err != nil {
		return nil, fmt.Errorf("response metadata: %w", err)
	}
	var snapshot responseSnapshot
	if err := json.Unmarshal(line, &snapshot); err != nil {
		return nil, fmt.Errorf("response metadata: %w", err)
	}
	if snapshot.Version != 1 || !validResponseID(snapshot.ID) {
		return nil, errors.New("invalid response metadata")
	}
	return &snapshot, nil
}

// loadResponse is the tab's committed response, or nil when it has none.
func loadResponse(root string) (*responseSnapshot, error) {
	snapshot, err := readResponseMeta(filepath.Join(root, responseFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return snapshot, err
}

// commitResponse publishes a staged snapshot by renaming its stage over
// response.bin, then deletes the legacy files. A failed rename keeps the
// previous response; a failed deletion is a warning.
func commitResponse(root string, snapshot responseSnapshot, rename func(from, to string) error) (warning, failure error) {
	if snapshot.stage == "" {
		return nil, errors.New("response is not staged")
	}
	if err := rename(snapshot.stage, filepath.Join(root, responseFile)); err != nil {
		return nil, err
	}
	for _, name := range legacyResponseFiles {
		if err := os.RemoveAll(filepath.Join(root, name)); err != nil && warning == nil {
			warning = fmt.Errorf("remove old response files: %w", err)
		}
	}
	return warning, nil
}

// discardResponse deletes a snapshot's stage file, if any.
func discardResponse(snapshot *responseSnapshot) {
	if snapshot != nil && snapshot.stage != "" {
		_ = os.Remove(snapshot.stage)
	}
}

// cleanupOrphanResponses deletes stage and body files a stopped VeloQL left.
// Only used when opening an owner before it has any running jobs.
func cleanupOrphanResponses(root string) {
	matches, _ := filepath.Glob(filepath.Join(root, responseFile+".*"))
	for _, path := range matches {
		if strings.HasSuffix(path, ".tmp") || strings.HasSuffix(path, ".body") {
			_ = os.Remove(path)
		}
	}
}

// cloneResponse copies a tab's committed response to a duplicate tab.
func cloneResponse(source, destination string) error {
	in, err := os.Open(filepath.Join(source, responseFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(destination, ".veloql-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), filepath.Join(destination, responseFile))
}
