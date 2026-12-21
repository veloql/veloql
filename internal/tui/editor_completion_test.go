package tui

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEditorCompletionDoesNotFlashStatusMessages(t *testing.T) {
	for _, modal := range []bool{false, true} {
		t.Run(fmt.Sprintf("vim=%v", modal), func(t *testing.T) {
			m := editorUsabilityFixture(t)
			p := m.neovimEditor
			editorLua(t, m, `local w,modal=...;_G.veloql_set_vim_mode(modal)
 vim.api.nvim_set_current_win(w);vim.api.nvim_buf_set_lines(0,0,-1,false,{'query Audit { __typename }'})`, nil, p.windows["query"], modal)
			if _, err := p.client.Input("<C-\\><C-n>i"); err != nil {
				t.Fatal(err)
			}
			editorWait(t, m, func() bool {
				var mode string
				editorLua(t, m, `return vim.api.nvim_get_mode().mode`, &mode)
				return mode == "i"
			})
			// Completion status can reverse WarningMsg's foreground onto the
			// command-cell background; inspect the rendered color either way.
			var warningColor int
			editorLua(t, m, `vim.api.nvim_win_set_cursor(...,{1,11});local hl=vim.api.nvim_get_hl(0,{name='WarningMsg',link=false});return hl.bg or hl.fg`, &warningColor, p.windows["query"])
			var mu sync.Mutex
			var messages []string
			warningCell := false
			if err := underlyingClient(p.client).Conn.RegisterHandler("redraw", func(events ...redrawEvent) {
				for i := range events {
					p.redraw(events[i : i+1])
					if events[i].kind != redrawFlush {
						continue
					}
					frame := p.snapshotFrame()
					mu.Lock()
					messages = append(messages, frame.command)
					if grid, ok := frame.grids[frame.commandGrid]; ok && grid.cells != nil {
						for x := 0; x < grid.width; x++ {
							if cell := grid.cells.CellAt(x, 0); cell != nil && cell.Style.Bg != nil {
								r, g, b, _ := cell.Style.Bg.RGBA()
								rgb := int(r>>8)<<16 | int(g>>8)<<8 | int(b>>8)
								warningCell = warningCell || rgb == warningColor
							}
						}
					}
					mu.Unlock()
				}
			}); err != nil {
				t.Fatal(err)
			}
			barriers := make(chan struct{}, 4)
			if err := underlyingClient(p.client).Conn.RegisterHandler("completion_test_barrier", func() { barriers <- struct{}{} }); err != nil {
				t.Fatal(err)
			}
			flush := func() {
				t.Helper()
				editorLua(t, m, `vim.cmd('redraw');vim.rpcnotify(vim.g.veloql_channel,'completion_test_barrier')`, nil)
				select {
				case <-barriers:
				case <-time.After(3 * time.Second):
					t.Fatal("native UI did not reach the completion barrier")
				}
			}
			editorLua(t, m, `vim.fn.complete(7,{})`, nil)
			flush()
			editorLua(t, m, `vim.fn.complete(7,{'AuditOther'})`, nil)
			var visible bool
			editorLua(t, m, `return vim.fn.pumvisible()==1 and vim.api.nvim_get_current_line()=='query Audit { __typename }'`, &visible)
			if !visible {
				t.Fatal("completion popup disappeared or inserted an unaccepted candidate")
			}
			flush()
			mu.Lock()
			observed := strings.Join(messages, "\n")
			warning := warningCell
			mu.Unlock()
			if strings.Contains(observed, "Pattern not found") || strings.Contains(observed, "match 1 of") || warning {
				t.Fatalf("routine completion flashed text or warning-background cells (background=%v)", warning)
			}
			var failure string
			editorLua(t, m, `local ok,err=pcall(vim.cmd,[[echoerr 'Completion test diagnostic']]);return ok and '' or tostring(err)`, &failure)
			if !strings.Contains(failure, "Completion test diagnostic") {
				t.Fatal("suppressing completion status also suppressed a native error")
			}
		})
	}
}
