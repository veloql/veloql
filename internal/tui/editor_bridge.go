package tui

import ed "github.com/veloql/veloql/internal/editor"

// The editor package owns the Neovim connection, the writer and the call
// API; the host names them here.
type (
	nvimConn   = ed.Conn
	nvimClient = ed.Client
)

var (
	startNvimConn         = ed.Start
	newNvimClient         = ed.NewClient
	errEditorNotAnswering = ed.ErrNotAnswering
	errEditorDeferred     = ed.ErrDeferred
	errEditorClosed       = ed.ErrClosed
)

const editorCallDeadline = ed.CallDeadline
