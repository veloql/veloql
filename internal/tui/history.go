package tui

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// historyFile is a tab's request history: one JSON line per send,
// oldest first, the newest historyLimit kept. It holds hashes and outcomes,
// never bodies or header values.
const (
	historyFile  = "history.jsonl"
	historyLimit = 50
)

type historyEntry struct {
	Time          time.Time `json:"time"`
	Operation     string    `json:"operation"`
	QueryHash     string    `json:"query_hash"`
	VariablesHash string    `json:"variables_hash"`
	Status        string    `json:"status"`
	ElapsedMS     int64     `json:"elapsed_ms"`
}

// hashText is the hex SHA-256 of text. Hashes are taken over the documents
// as written, before {{templates}} resolve, so no resolved secret is hashed.
func hashText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// historyStatus is the HTTP status of a send that got one, else its outcome.
func historyStatus(status string, err error) string {
	switch {
	case status != "":
		return status
	case errors.Is(err, context.DeadlineExceeded):
		return "Timed out"
	case errors.Is(err, context.Canceled):
		return "Cancelled"
	}
	return "Failed"
}

// appendHistory adds entry to dir's history, keeping the newest historyLimit,
// and replaces the file whole so a reader never sees half a write. The
// worker calls it; a tab sends one request at a time.
func appendHistory(dir string, entry historyEntry) error {
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	lines := readHistoryLines(dir)
	lines = append(lines, line)
	if len(lines) > historyLimit {
		lines = lines[len(lines)-historyLimit:]
	}
	out, err := os.CreateTemp(dir, ".veloql-history-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	_, err = out.Write(append(bytes.Join(lines, []byte("\n")), '\n'))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(out.Name(), filepath.Join(dir, historyFile))
}

// readHistoryLines are dir's history lines that parse, oldest first.
func readHistoryLines(dir string) [][]byte {
	data, err := os.ReadFile(filepath.Join(dir, historyFile))
	if err != nil {
		return nil
	}
	var lines [][]byte
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		if json.Valid(scanner.Bytes()) {
			lines = append(lines, append([]byte(nil), scanner.Bytes()...))
		}
	}
	return lines
}

// requestHistorySheet is the tab's history as a table, newest first: when,
// operation, status, time, and whether the query and variables were the
// documents as they are now (queryHash and variablesHash), told from the
// stored hashes, since history stores no text.
func requestHistorySheet(dir, queryHash, variablesHash string, now time.Time) *sheet {
	s := &sheet{}
	lines := readHistoryLines(dir)
	if len(lines) == 0 {
		s.add(sheetSpan{"No requests sent from this tab yet.", ""})
		return s
	}
	same := func(hash, current string) sheetSpan {
		if hash == current {
			return sheetSpan{"current", ""}
		}
		return sheetSpan{"earlier edit", sheetLabel}
	}
	rows := [][]sheetSpan{{{"When", sheetLabel}, {"Operation", sheetLabel}, {"Status", sheetLabel}, {"Time", sheetLabel}, {"Query", sheetLabel}, {"Variables", sheetLabel}}}
	for i := len(lines) - 1; i >= 0; i-- {
		var e historyEntry
		if json.Unmarshal(lines[i], &e) != nil {
			continue
		}
		operation := e.Operation
		if operation == "" {
			operation = "(anonymous)"
		}
		rows = append(rows, []sheetSpan{{sheetTime(e.Time, now), ""}, {operation, ""}, {e.Status, statusGroup(e.Status)},
			{formatElapsed(time.Duration(e.ElapsedMS) * time.Millisecond), ""}, same(e.QueryHash, queryHash), same(e.VariablesHash, variablesHash)})
	}
	s.table(rows)
	return s
}
