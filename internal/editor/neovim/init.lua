-- VeloQL-owned profile. No user config or third-party editor plugins.
-- The host sets g:veloql_channel and g:veloql_composer_enabled before it
-- attaches, which is when --embed sources this profile.
_G.veloql_composer_enabled = vim.g.veloql_composer_enabled
-- 'builtin': the host's Go language service (internal/gql) serves GraphQL
-- documents; anything else leaves editing without a language service.
-- Tests that substitute a language server set g:veloql_language_service.
vim.g.veloql_language_service = os.getenv('VELOQL_EDITOR_LSP') == 'builtin'
-- The runtime path is Neovim's runtime and this profile's directory: no
-- tree-sitter parser directory, and no site directories from
-- XDG_DATA_DIRS, whose ftdetect and plugin files another program may have
-- installed. The profile's modules are in lua/veloql beside it. vim.loader keeps every Lua module VeloQL
-- requires, its own and the runtime's, as bytecode that string.dump wrote the
-- first time, in Neovim's cache directory; a changed source
-- (size or time) is compiled again. VeloQL pins one Neovim, so the bytecode
-- always matches its LuaJIT.
vim.o.runtimepath = vim.env.VIMRUNTIME .. ',' .. vim.fs.dirname(debug.getinfo(1, 'S').source:sub(2)):gsub(',', '\\,')
vim.o.packpath = vim.env.VIMRUNTIME
vim.loader.enable()
-- Rarely used host functions load their module on the first call. The stub
-- stays: it calls the module's function, so a test that replaces the global
-- and a reset that restores it both keep working.
local function lazy(module, names)
  for _, name in ipairs(names) do
    _G[name] = function(...) return require(module)[name](...) end
  end
end
lazy('veloql.syntax', { 'veloql_indent' })
lazy('veloql.lsp', { 'veloql_lsp_notify', 'veloql_lsp_reply', 'veloql_start', 'veloql_schema_updated' })
lazy('veloql.environment', { 'veloql_update_environment_preview', 'veloql_set_environment_context', 'veloql_complete_environment' })
lazy('veloql.actions', { 'veloql_execute', 'veloql_text_action', 'veloql_apply_native_bindings', 'veloql_copy_selection',
  'veloql_copy_text' })
lazy('veloql.response', { 'veloql_json_line_tokens' })
lazy('veloql.composer', { 'veloql_composer_documents', 'veloql_composer_pending', 'veloql_composer_apply',
  'veloql_composer_release_unowned', 'veloql_composer_commit', 'veloql_composer_jump', 'veloql_composer_reveal_change' })
lazy('veloql.lifecycle', { 'veloql_flush_requests', 'veloql_request_residency', 'veloql_release_requests', 'veloql_trim_requests' })
local S = require('veloql.state')

vim.g.veloql_nonmodal = S.nonmodal
vim.opt.hidden = true
-- Rows past a document's end stay blank, not Neovim's "~".
vim.opt.fillchars:append({ eob = ' ' })
vim.opt.swapfile = false
vim.opt.backup = false
vim.opt.writebackup = true
vim.opt.backupcopy = 'no'
-- Source autosaves use OS buffering. Explicit checkpoints persist undo and
-- synchronize storage; doing that after every character stalls native input.
vim.opt.fsync = false
-- Fresh buffers load native undo normally. Managed autosave disables only its
-- local automatic writes after loading; explicit checkpoints still use wundo.
vim.opt.undofile = true
vim.fn.mkdir(S.root .. '/undo', 'p')
vim.opt.undodir = S.root .. '/undo'
vim.opt.mouse = 'a'
vim.opt.termguicolors = true
vim.opt.number = true
vim.opt.signcolumn = 'yes'
vim.opt.laststatus = 0
vim.opt.showmode = not S.nonmodal
vim.opt.cmdheight = 1
-- Keep document lines intact; native horizontal scrolling reveals long lines.
vim.opt.wrap = false
vim.opt.smoothscroll = false
vim.opt.tabstop = 2
vim.opt.shiftwidth = 2
vim.opt.expandtab = true
vim.opt.completeopt = { 'menu', 'menuone', 'noselect' }
-- Automatic completion should not flash scan/match status in the command row.
-- Native popup candidates and actual errors remain available.
vim.opt.shortmess:append('Ic')
-- VeloQL names every document, so Neovim's filetype detection, filetype
-- plugins and indent scripts are not loaded. A document's
-- filetype comes from its extension, and the few settings those scripts made
-- are made here. The host turns them off before the profile (neovimArgs).
-- Neovim's regex syntax is not loaded either: a tokenizer in a decoration
-- provider colors the documents, for the lines being drawn.
-- did_load_filetypes keeps a later :syntax or :filetype command from loading
-- detection.
vim.g.did_load_filetypes = 1
local document_filetypes = {graphql='graphql', json='json', jsonc='jsonc'}
vim.api.nvim_create_autocmd({'BufReadPost','BufNewFile'}, {callback=function(ev)
  local ft=document_filetypes[vim.fn.fnamemodify(ev.match,':e')]
  if ft and vim.bo[ev.buf].filetype=='' then vim.bo[ev.buf].filetype=ft end
end})
vim.api.nvim_create_autocmd('FileType', {pattern={'graphql','json','jsonc'}, callback=function(ev)
  local bo = vim.bo[ev.buf]
  bo.indentexpr = 'v:lua.veloql_indent()'
  bo.indentkeys = '0{,0},0),0[,0],!^F,o,O'
  bo.formatoptions = bo.formatoptions:gsub('t', '')
  if ev.match == 'graphql' then
    bo.comments, bo.commentstring = ':#', '# %s'
    bo.iskeyword = bo.iskeyword .. ',$,@-@'
    bo.softtabstop = 2
  elseif ev.match == 'jsonc' then
    bo.comments, bo.commentstring = 'sO:* -,mO:*  ,exO:*/,s1:/*,mb:*,ex:*/,://', '// %s'
  else
    bo.comments, bo.commentstring = '', ''
  end
  require('veloql.highlight').attach(ev.buf, ev.match)
end})
-- The host owns the editor's lifetime; native quit/window-close commands have
-- nowhere useful to return to. Abort them before any pane is removed.
vim.api.nvim_create_autocmd({ 'QuitPre', 'ExitPre' }, { callback = function()
  error('VeloQL owns this editor. Use F6 for request controls or Ctrl+Q to exit VeloQL.', 0)
end })
local protected_commands = { quit=true, quitall=true, qall=true, wq=true, wqall=true, xit=true, xall=true, exit=true, cquit=true, restart=true,
  close=true, only=true, tabclose=true, tabonly=true, bdelete=true, bwipeout=true, suspend=true, stop=true }
local function explain_editor_lifetime()
  S.notify('veloql_error', 'VeloQL owns editor panes; use F6 or Ctrl+Q.')
end
vim.api.nvim_create_autocmd('CmdlineLeave', { callback = function()
  if vim.fn.getcmdtype() ~= ':' then return end
  local command = vim.fn.getcmdline()
  while command ~= '' do
    local ok, parsed = pcall(vim.api.nvim_parse_cmd, command, {})
    if not ok then return end
    if protected_commands[parsed.cmd] then
      vim.cmd('let v:event.abort = v:true')
      explain_editor_lifetime()
      return
    end
    command = parsed.nextcmd or ''
  end
end })
for _, key in ipairs({'ZZ','ZQ','<C-z>','<C-w>c','<C-w><C-c>','<C-w>q','<C-w><C-q>','<C-w>o','<C-w><C-o>'}) do
  vim.keymap.set('n',key,explain_editor_lifetime)
end
require('veloql.documents')
require('veloql.keys')
vim.api.nvim_set_hl(0, 'Normal', { fg = '#D4D7DF', bg = '#111214' })
vim.api.nvim_set_hl(0, 'NormalFloat', { fg = '#D4D7DF', bg = '#1B1D28' })
vim.api.nvim_set_hl(0, 'LineNr', { fg = '#84899B', bg = '#111214' })
vim.api.nvim_set_hl(0, 'SignColumn', { bg = '#111214' })
vim.api.nvim_set_hl(0, 'EndOfBuffer', { fg = '#282A39', bg = '#111214' })
vim.api.nvim_set_hl(0, 'Pmenu', { fg = '#D4D7DF', bg = '#1B1D28' })
vim.api.nvim_set_hl(0, 'PmenuSel', { fg = '#8BB7FA', bg = '#323242' })
-- Read-only dialogs (sheets): headings and labels in the palette, outcomes
-- in the groups the editors already show for strings and diagnostics.
vim.api.nvim_set_hl(0, 'VeloqlSheetHeading', { fg = '#D4D7DF', bold = true })
vim.api.nvim_set_hl(0, 'VeloqlSheetLabel', { fg = '#84899B' })
vim.api.nvim_set_hl(0, 'VeloqlSheetGood', { link = 'String' })
vim.api.nvim_set_hl(0, 'VeloqlSheetBad', { link = 'DiagnosticError' })
vim.api.nvim_set_hl(0, 'VeloqlSheetWarn', { link = 'DiagnosticWarn' })
vim.diagnostic.config({ virtual_text = true, signs = true, underline = true, update_in_insert = true })

require('veloql.format')

vim.api.nvim_create_autocmd('FileType', { pattern = 'graphql', callback = function(ev) _G.veloql_start(ev.buf) end })
vim.api.nvim_create_autocmd({ 'TextChanged', 'TextChangedI', 'TextChangedP', 'BufEnter', 'BufWritePost', 'ModeChanged', 'DiagnosticChanged', 'LspAttach' }, { callback = function() vim.schedule(_G.veloql_publish) end })
vim.api.nvim_create_autocmd({'CursorMoved','CursorMovedI'}, {callback=function()
 local _,scrolled=S.composer_cursor(vim.api.nvim_get_current_win())
 if scrolled then return end
 if _G.veloql_composer_enabled and vim.bo.filetype=='graphql' then _G.veloql_publish() end
end})
-- Resolution previews, environment completion and variables validation
-- load their modules with the first Variables or Headers document.
vim.api.nvim_create_autocmd({'TextChanged','TextChangedI','TextChangedP','BufEnter'},{callback=function(ev)
 if vim.b[ev.buf].veloql_variables or vim.b[ev.buf].veloql_headers then _G.veloql_update_environment_preview(ev.buf) end
end})
vim.api.nvim_create_autocmd('TextChangedI',{callback=function()
 if vim.b.veloql_variables or vim.b.veloql_headers then
  local b=vim.api.nvim_get_current_buf()
  vim.schedule(function() if vim.api.nvim_get_current_buf()==b then _G.veloql_complete_environment() end end)
 end
end})
vim.api.nvim_create_autocmd({'TextChanged','TextChangedI','TextChangedP','BufEnter'},{callback=function(ev)
 if vim.b[ev.buf].veloql_variables then require('veloql.panes').validate_variables(ev.buf) end
end})
require('veloql.panes')


-- The host API sits beside this profile (host.lua): the host calls only the
-- veloql_ functions defined here and there, through veloql_call.
dofile(vim.fs.joinpath(vim.fs.dirname(debug.getinfo(1, 'S').source:sub(2)), 'host.lua'))
