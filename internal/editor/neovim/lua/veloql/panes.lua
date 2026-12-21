local S=require('veloql.state')
local D=require('veloql.documents')
local F=require('veloql.format')
-- Pane windows, focus, scrolling and the documents a request reads.
local P={}
local json_namespace = vim.api.nvim_create_namespace('veloql-input-json')
function P.validate_variables(b)
 -- Header syntax/semantics come from the revision-guarded Go parser. Keeping
 -- a second Lua validator produces duplicate, divergent diagnostic messages.
 if not vim.api.nvim_buf_is_valid(b) or not vim.b[b].veloql_variables then return end
 local label='GraphQL variables'
 local text=table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')
 local ok,result=pcall(vim.json.decode,text)
 local message
 if not ok then message='Invalid JSON: '..tostring(result)
 elseif not text:match('^%s*{') then message=label..' must be a JSON object'
 end
 local diagnostics={}
 if message then table.insert(diagnostics,{lnum=0,col=0,severity=vim.diagnostic.severity.ERROR,message=message,source=label}) end
 vim.diagnostic.set(json_namespace,b,diagnostics)
end
-- Wheel input is a synchronous window operation, never queued mouse input.
-- Reuse native scroll commands and preserve input mode, mappings and focus.
function _G.veloql_scroll(win,direction)
 if not vim.api.nvim_win_is_valid(win) then return end
 local keys=({up=string.char(25),down=string.char(5),left='zh',right='zl'})[direction]
 if keys then
  local mode=vim.api.nvim_get_mode().mode
  local origin=S.composer_cursor(win)
  vim.fn.win_execute(win,'noautocmd normal! '..keys)
  -- Scrolling may relocate the native cursor to keep it on screen. That is
  -- viewport movement, not a Composer selection change; do not publish it.
  -- CursorMoved may fire after noautocmd normal returns, so identify that exact
  -- position too. Real keyboard/click movement still publishes immediately.
  local b=vim.api.nvim_win_get_buf(win)
  S.scroll_cursors[win]={pos=vim.api.nvim_win_get_cursor(win),origin=origin,buf=b,tick=vim.api.nvim_buf_get_changedtick(b)}
  if S.nonmodal and win==vim.api.nvim_get_current_win() and vim.bo.modifiable and (mode=='n' or mode:sub(1,1)=='i') then vim.cmd('startinsert') end
 end
end
-- The user is back in this buffer (terminal focus, a closed dialog, a key):
-- a popup that appears from now on is theirs, not an orphan of the blur.
function _G.veloql_refocus(path)
 local b=vim.fn.bufnr(path)
 if b>=0 then S.blurred_buffers[b]=nil end
end
-- Whether a blur is remembered for the buffer (read by tests).
function _G.veloql_blurred(path)
 local b=vim.fn.bufnr(path)
 return b>=0 and S.blurred_buffers[b]==true
end
function _G.veloql_focus_pane(win)
 if not vim.api.nvim_win_is_valid(win) then return end
 S.blurred_buffers[vim.api.nvim_win_get_buf(win)]=nil
 if vim.api.nvim_get_current_win()~=win then
  -- Keep Insert active when switching between desktop-editable panes.
  -- stopinsert is deferred and can otherwise override the new pane's startinsert.
  if not S.nonmodal or not vim.bo[vim.api.nvim_win_get_buf(win)].modifiable then vim.cmd('stopinsert') end
  _G.veloql_dismiss();vim.api.nvim_set_current_win(win)
 end
 if S.nonmodal and vim.bo.modifiable and vim.api.nvim_get_mode().mode=='n' then vim.cmd('startinsert') end
 _G.veloql_publish()
end
function _G.veloql_configure_panes(configs,focus)
 local visible={}
 for _,config in ipairs(configs) do
  local b=vim.fn.bufadd(config.path);vim.fn.bufload(b)
  -- Just read: it matches its file and undo file until it changes.
  if not vim.b[b].veloql_document then vim.b[b].veloql_checkpoint_tick=vim.api.nvim_buf_get_changedtick(b) end
  vim.b[b].veloql_document=true
  if config.name~='response' then vim.bo[b].filetype=config.filetype end
  vim.b[b].veloql_pane=config.name
  vim.b[b].veloql_variables=config.name=='variables'
  vim.b[b].veloql_headers=config.name=='headers'
  vim.b[b].veloql_readonly=config.readonly
  vim.bo[b].readonly=config.readonly;vim.bo[b].modifiable=not config.readonly
  if config.readonly then vim.bo[b].buftype='nofile';vim.bo[b].bufhidden='hide' end
  local win=S.pane_windows[config.name]
  if win and vim.api.nvim_win_is_valid(win) and vim.api.nvim_win_get_buf(win)~=b then
   -- A new owner gets a new window/grid identity. Delayed redraws for the
   -- previous document must never be painted under the new selection.
   D.remember_pane(config.name,win)
   S.scroll_cursors[win]=nil
   vim.api.nvim_win_close(win,true)
   win=nil
  end
  if not win or not vim.api.nvim_win_is_valid(win) then
   win=vim.api.nvim_open_win(b,false,{external=true,width=config.width,height=config.height})
   S.pane_windows[config.name]=win
   D.restore_pane(config.name,win,b)
  else
   vim.api.nvim_win_set_config(win,{external=true,width=config.width,height=config.height})
  end
  visible[config.name]=win
  if config.name=='environments' then
   -- A read-only dialog is a sheet: no line numbers or sign column, on the
   -- dialog's panel. The environment editor keeps the editor's chrome.
   local sheet=config.readonly
   vim.wo[win].number=not sheet
   vim.wo[win].signcolumn=sheet and 'no' or 'yes'
   vim.wo[win].winhighlight=sheet and 'Normal:NormalFloat,EndOfBuffer:NormalFloat' or ''
  end
  if config.name=='response' then require('veloql.response').show(b,win,config) end
  if config.name=='query' then _G.veloql_query_window=win end
  P.validate_variables(b)
 _G.veloql_update_environment_preview(b)
 end
 for name,win in pairs(S.pane_windows) do
  if not visible[name] then if vim.api.nvim_win_is_valid(win) then D.remember_pane(name,win);vim.api.nvim_win_close(win,true) end;S.pane_windows[name]=nil end
 end
 local target=visible[focus] or visible.query or visible.variables or visible.headers or visible.response or visible.environments
 if target then _G.veloql_focus_pane(target) end
 _G.veloql_save_session()
 _G.veloql_publish()
 return visible
end
-- Geometry-only changes never reinitialize buffers, restart filetype/LSP
-- hooks, revalidate documents, change focus, or perform filesystem writes.
function _G.veloql_resize_panes(configs)
 for _,config in ipairs(configs) do
  local win=assert(S.pane_windows[config.name])
  local current=vim.api.nvim_win_get_config(win)
  if current.width~=config.width or current.height~=config.height then
   vim.api.nvim_win_set_config(win,{external=true,width=config.width,height=config.height})
  end
 end
end
function _G.veloql_set_response(path,text)
 local b=vim.fn.bufadd(path);vim.fn.bufload(b)
 -- Host updates must not trigger Neovim's readonly-file confirmation prompt.
 vim.bo[b].readonly=false;vim.bo[b].modifiable=true
 vim.api.nvim_buf_set_lines(b,0,-1,false,vim.split(text,'\n',{plain=true}))
 vim.bo[b].modified=false;vim.bo[b].readonly=true;vim.bo[b].modifiable=false
 vim.b[b].veloql_readonly=true;vim.bo[b].buftype='nofile'
end
-- A read-only dialog's sheet: its text, highlight marks over byte ranges,
-- and regions colored by the documents' tokenizer (graphql or json).
local sheet_namespace = vim.api.nvim_create_namespace('veloql-sheet')
function _G.veloql_set_sheet(path,text,marks,regions)
 _G.veloql_set_response(path,text)
 local b=vim.fn.bufnr(path)
 vim.api.nvim_buf_clear_namespace(b,sheet_namespace,0,-1)
 for _,m in ipairs(type(marks)=='table' and marks or {}) do
  vim.api.nvim_buf_set_extmark(b,sheet_namespace,m.row,m.col,{end_col=m.end_col,hl_group=m.group,priority=110})
 end
 local H=require('veloql.highlight')
 for _,region in ipairs(type(regions)=='table' and regions or {}) do
  local lines=vim.api.nvim_buf_get_lines(b,region.first,region.last+1,false)
  local state='-'
  local src=function(r) return lines[r] end
  for r=1,#lines do
   local t
   if region.language=='graphql' then t,state=H.graphql_line(lines[r],state)
   else t,state=H.json_line(src,r,state,false) end
   for k=1,#t,4 do
    if t[k+2] and t[k+1]>t[k] then
     vim.api.nvim_buf_set_extmark(b,sheet_namespace,region.first+r-1,t[k],{end_col=t[k+1],hl_group=t[k+2],priority=100})
    end
   end
  end
 end
end
-- The environment editor marks the block of the environment the current
-- workspace uses: its key at the start of a line, then a colon.
local environment_mark=vim.api.nvim_create_namespace('veloql-environment-mark')
function _G.veloql_mark_environment(path,name)
 local b=vim.fn.bufnr(path)
 if b<0 then return end
 vim.api.nvim_buf_clear_namespace(b,environment_mark,0,-1)
 if type(name)~='string' or name=='' then return end
 local key='"'..name..'"'
 for i,line in ipairs(vim.api.nvim_buf_get_lines(b,0,-1,false)) do
  local s=line:find(key,1,true)
  if s and line:sub(1,s-1):match('^%s*$') and line:sub(s+#key):match('^%s*:') then
   vim.api.nvim_buf_set_extmark(b,environment_mark,i-1,0,{virt_text={{'  ◀ this workspace','VeloqlSheetLabel'}},virt_text_pos='eol'})
   return
  end
 end
end
-- Send reads the live buffers as they are: it never waits for a Format in
-- flight. A large document waiting for its typing pause is saved with the
-- request.
function _G.veloql_send_documents(query_path,variables_path,headers_path)
 for _,path in ipairs({query_path,variables_path,headers_path}) do
  local b=vim.fn.bufnr(path)
  if b>0 then D.save_pending(b) end
 end
 return _G.veloql_request_documents(query_path,variables_path,headers_path)
end
function _G.veloql_request_documents(query_path,variables_path,headers_path)
 local function read(path)
  local b=vim.fn.bufadd(path);vim.fn.bufload(b)
  return table.concat(vim.api.nvim_buf_get_lines(b,0,-1,false),'\n')
 end
 return {query=read(query_path),variables=read(variables_path),headers=headers_path and read(headers_path) or '{}'}
end
return P
