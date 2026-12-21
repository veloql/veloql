-- The host API: the functions VeloQL's Go host calls, beside the veloql_
-- functions of init.lua. The host never sends Lua source: every call is
-- veloql_call(name, ...) (call.lua), which runs the veloql_ function named.

-- veloql_call is the host's one entry point. name must be a veloql_ function.
function _G.veloql_call(name, ...)
 local f = type(name) == 'string' and name:match('^veloql_[%w_]+$') and rawget(_G, name)
 if type(f) ~= 'function' then error('VeloQL: no editor function ' .. tostring(name)) end
 return f(...)
end

-- veloql_nonmodal reports the editing mode Neovim is in (Vim mode is false).
function _G.veloql_nonmodal()
 return vim.g.veloql_nonmodal == true
end

-- veloql_request_headers is the Headers document of a request.
function _G.veloql_request_headers(query, variables, headers)
 return _G.veloql_request_documents(query, variables, headers).headers
end

-- veloql_header_snapshot is a loaded Headers buffer's text and revision, or
-- buffer 0 when it is not loaded.
function _G.veloql_header_snapshot(path)
 local b = vim.fn.bufnr(path)
 if b < 0 or not vim.api.nvim_buf_is_loaded(b) or not vim.b[b].veloql_headers then return {buffer=0,revision=0,text=''} end
 return {buffer=b,revision=vim.api.nvim_buf_get_changedtick(b),text=table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')}
end

-- veloql_set_header_diagnostics publishes the host's Headers validation for
-- the revision it checked.
function _G.veloql_set_header_diagnostics(b, path, revision, message, line, column)
 if not vim.api.nvim_buf_is_valid(b) or not vim.api.nvim_buf_is_loaded(b) or not vim.b[b].veloql_headers or vim.fn.bufnr(path)~=b or vim.api.nvim_buf_get_changedtick(b)~=revision then return end
 local ns=vim.api.nvim_create_namespace('veloql-header-semantics')
 local diagnostics={}
 if message~='' then diagnostics={{lnum=line,col=column,severity=vim.diagnostic.severity.ERROR,message=message,source='Headers',user_data={revision=revision}}} end
 -- Setting identical diagnostics still emits DiagnosticChanged, which publishes
 -- another editor state. Headers state validation must not feed itself forever.
 local current=vim.diagnostic.get(b,{namespace=ns})
 if #current==#diagnostics then
  if #current==0 then return end
  local d=current[1]
  if d.message==message and d.lnum==line and d.col==column and d.severity==vim.diagnostic.severity.ERROR and d.source=='Headers' and d.user_data and d.user_data.revision==revision then return end
 end
 vim.diagnostic.set(ns,b,diagnostics)
end

-- veloql_reload_environment reloads external edits of a loaded environment
-- buffer.
function _G.veloql_reload_environment(path)
 local b = vim.fn.bufnr(path)
 if b >= 0 then vim.bo[b].autoread = true; vim.cmd('silent checktime ' .. b) end
end

-- veloql_environment_source is the environment buffer's revision, and its
-- text when the revision differs from previous.
function _G.veloql_environment_source(path, previous)
 local b = vim.fn.bufnr(path)
 if b < 0 or not vim.api.nvim_buf_is_loaded(b) then error('Environment buffer is unavailable') end
 local revision = b .. ':' .. vim.api.nvim_buf_get_changedtick(b)
 if revision == previous then return {Revision=revision,Changed=false} end
 return {Revision=revision,Changed=true,Text=table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')}
end

-- veloql_set_environment_diagnostics shows the host's environment error, at
-- the line and column it names.
function _G.veloql_set_environment_diagnostics(path, message)
 local b = vim.fn.bufnr(path)
 if b < 0 then return end
 local ns = vim.api.nvim_create_namespace('veloql-environments')
 local diags = {}
 if message ~= '' then
  local line, col = message:match('line (%d+), column (%d+)')
  diags = {{lnum=math.max(0,(tonumber(line) or 1)-1),col=math.max(0,(tonumber(col) or 1)-1),severity=vim.diagnostic.severity.ERROR,message=message,source='Environments'}}
 end
 vim.diagnostic.set(ns, b, diags)
end

-- veloql_release_response deletes a response's buffer unless it is shown.
function _G.veloql_release_response(name)
 local b = vim.fn.bufnr(name)
 if b > 0 and vim.api.nvim_buf_get_name(b) == name and #vim.fn.win_findbuf(b) == 0 then vim.api.nvim_buf_delete(b, {force=true}) end
end

-- veloql_stage_response loads a stored response as the hidden read-only
-- buffer name: no autocommands, undo, undo file, swap
-- file, filetype or syntax. The file at path is a line of JSON metadata, then
-- the body; the metadata's head and raw flag stay with the buffer for the
-- HTTP view. A stored response never changes, so a loaded buffer is kept as
-- it is: resetting its options costs as much as loading it.
function _G.veloql_stage_response(name, path)
 local b = vim.fn.bufnr(name)
 if b > 0 and vim.api.nvim_buf_get_name(b) == name and vim.api.nvim_buf_is_loaded(b) and vim.b[b].veloql_response then return end
 b = vim.fn.bufadd(name)
 vim.bo[b].swapfile = false; vim.bo[b].undolevels = -1; vim.bo[b].undofile = false
 vim.bo[b].buftype = 'nofile'; vim.bo[b].bufhidden = 'hide'
 local ignore = vim.o.eventignore
 vim.o.eventignore = 'all'
 local ok, err = pcall(function()
  vim.fn.bufload(b)
  vim.api.nvim_buf_call(b, function() vim.cmd('silent keepalt 0read ' .. vim.fn.fnameescape(path)) end)
  -- :0read puts the file above the buffer's one empty line.
  local meta = vim.json.decode(vim.api.nvim_buf_get_lines(b, 0, 1, true)[1], {luanil={object=true,array=true}})
  vim.api.nvim_buf_set_lines(b, -2, -1, true, {})
  vim.api.nvim_buf_set_lines(b, 0, 1, true, {})
  vim.b[b].veloql_response = {head=meta.head or {}, raw=meta.raw == true}
 end)
 vim.o.eventignore = ignore
 if not ok then
  pcall(vim.api.nvim_buf_delete, b, {force=true})
  error(err, 0)
 end
 vim.bo[b].modified = false; vim.bo[b].readonly = true; vim.bo[b].modifiable = false
 vim.bo[b].syntax = ''
 vim.b[b].veloql_readonly = true
end

-- veloql_release_old_responses deletes the hidden buffers of a tab's
-- responses (names starting with prefix) other than current and previous.
function _G.veloql_release_old_responses(prefix, current, previous)
 for _, b in ipairs(vim.api.nvim_list_bufs()) do
  local name = vim.api.nvim_buf_get_name(b)
  if name:sub(1, #prefix) == prefix then
   local id = name:sub(#prefix + 1)
   if id ~= current and id ~= previous and #vim.fn.win_findbuf(b) == 0 then vim.api.nvim_buf_delete(b, {force=true}) end
  end
 end
end
