// Package editor is VeloQL's side of the embedded Neovim: the msgpack-RPC
// connection (Conn, on go-client's rpc.Endpoint), the FIFO writer every
// write goes through (Client), the typed call API (Fn, Client.Call), and the
// Lua profile. It knows nothing of tabs or workspaces.
package editor
