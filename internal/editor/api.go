package editor

import _ "embed"

// Fn names a veloql_ function of the editor profile (neovim/init.lua and
// neovim/host.lua). The host calls nothing else in Neovim and sends no Lua
// source: every call runs callChunk, which passes the name and the
// arguments to veloql_call.
type Fn string

//go:embed neovim/call.lua
var callChunk string

// callArgs are nvim_exec_lua's arguments for a call of fn.
func callArgs(fn Fn, args []interface{}) []interface{} {
	return []interface{}{callChunk, append([]interface{}{string(fn)}, args...)}
}

const (
	FnApplyNativeBindings       Fn = "veloql_apply_native_bindings"
	FnBlur                      Fn = "veloql_blur"
	FnCancelFormatting          Fn = "veloql_cancel_formatting"
	FnComposerApply             Fn = "veloql_composer_apply"
	FnCopyText                  Fn = "veloql_copy_text"
	FnCopySelection             Fn = "veloql_copy_selection"
	FnComposerCommit            Fn = "veloql_composer_commit"
	FnComposerDocuments         Fn = "veloql_composer_documents"
	FnComposerJump              Fn = "veloql_composer_jump"
	FnComposerPending           Fn = "veloql_composer_pending"
	FnComposerReleaseUnowned    Fn = "veloql_composer_release_unowned"
	FnComposerRevealChange      Fn = "veloql_composer_reveal_change"
	FnConfigurePanes            Fn = "veloql_configure_panes"
	FnEnvironmentSource         Fn = "veloql_environment_source"
	FnExecute                   Fn = "veloql_execute"
	FnFlushRequests             Fn = "veloql_flush_requests"
	FnFocusPane                 Fn = "veloql_focus_pane"
	FnFormat                    Fn = "veloql_format"
	FnFormatDone                Fn = "veloql_format_done"
	FnLSPNotify                 Fn = "veloql_lsp_notify"
	FnLSPReply                  Fn = "veloql_lsp_reply"
	FnHeaderSnapshot            Fn = "veloql_header_snapshot"
	FnNonmodal                  Fn = "veloql_nonmodal"
	FnPaste                     Fn = "veloql_paste"
	FnRefocus                   Fn = "veloql_refocus"
	FnReleaseCapture            Fn = "veloql_release_capture"
	FnReleaseOldResponses       Fn = "veloql_release_old_responses"
	FnReleaseRequests           Fn = "veloql_release_requests"
	FnReleaseResponse           Fn = "veloql_release_response"
	FnReloadEnvironment         Fn = "veloql_reload_environment"
	FnRequestDocuments          Fn = "veloql_request_documents"
	FnSendDocuments             Fn = "veloql_send_documents"
	FnRequestHeaders            Fn = "veloql_request_headers"
	FnResizePanes               Fn = "veloql_resize_panes"
	FnSaveSession               Fn = "veloql_save_session"
	FnSchemaUpdated             Fn = "veloql_schema_updated"
	FnScroll                    Fn = "veloql_scroll"
	FnSetEnvironmentContext     Fn = "veloql_set_environment_context"
	FnSetEnvironmentDiagnostics Fn = "veloql_set_environment_diagnostics"
	FnSetHeaderDiagnostics      Fn = "veloql_set_header_diagnostics"
	FnSetResponse               Fn = "veloql_set_response"
	FnSetSheet                  Fn = "veloql_set_sheet"
	FnMarkEnvironment           Fn = "veloql_mark_environment"
	FnRepublishQuery            Fn = "veloql_republish_query"
	FnSetVimMode                Fn = "veloql_set_vim_mode"
	FnStageResponse             Fn = "veloql_stage_response"
	FnTextAction                Fn = "veloql_text_action"
	FnTrimRequests              Fn = "veloql_trim_requests"
)
