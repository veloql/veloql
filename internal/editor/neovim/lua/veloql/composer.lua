local S=require('veloql.state')
local F=require('veloql.format')
-- Composer transactions on the managed documents.
local M={}
-- Composer edits use the same managed buffers, autosave and native undo as typing.
function M.veloql_composer_documents(query_path,variables_path)
 local docs=_G.veloql_request_documents(query_path,variables_path)
 local cursor={1,0};local win=_G.veloql_query_window
 if win and vim.api.nvim_win_is_valid(win) and vim.uv.fs_realpath(vim.api.nvim_buf_get_name(vim.api.nvim_win_get_buf(win)))==vim.uv.fs_realpath(query_path) then cursor=S.composer_cursor(win) end
 return {Query=docs.query,Variables=docs.variables,Line=cursor[1],Column=cursor[2]}
end
local composer_sequence=0
function M.veloql_composer_pending(path)
 for _,tx in pairs(F.composer_transactions) do if tx.query.path==path then return true end end
 return false
end
function M.veloql_composer_apply(query_path,variables_path,old_query,old_variables,query,variables)
 if _G.veloql_composer_pending(query_path) then return 0 end
 local q,v=F.document_snapshot(query_path),F.document_snapshot(variables_path)
 if not q or not v or q.text~=old_query or v.text~=old_variables then return 0 end
 -- Ordinary formatting must not race preparation of either captured buffer.
 F.cancel_format(query_path);F.cancel_format(variables_path)
 composer_sequence=composer_sequence+1
 local id=composer_sequence
 local tx={query=q,variables=v,proposed_variables=variables}
 F.composer_transactions[id]=tx
 local function prepared(output,formatted)
  if F.composer_transactions[id]~=tx then return end
  tx.output=output;tx.formatted=formatted
  S.notify('veloql_composer_ready',id)
 end
 if query~=old_query then F.schedule_format(query_path,query,prepared)
 else vim.schedule(function() prepared(query,false) end) end
 return id
end
-- An apply the host was handed back unfinished still ran, but the host never
-- learned its id and will never commit it. Roll back every transaction the
-- host does not own (owned: the ids it waits for), as an unauthorized commit
-- would.
function M.veloql_composer_release_unowned(owned)
 local keep={}
 for _,id in ipairs(owned or {}) do keep[id]=true end
 for id in pairs(F.composer_transactions) do
  if not keep[id] then F.composer_transactions[id]=nil end
 end
end
function M.veloql_composer_commit(id,authorized)
 local tx=F.composer_transactions[id]
 F.composer_transactions[id]=nil
 if not tx or not authorized or not tx.output or not F.snapshot_current(tx.query) or not F.snapshot_current(tx.variables) then return 'Query changed; try again' end
 if not vim.bo[tx.query.buf].modifiable or not vim.bo[tx.variables.buf].modifiable then return 'Query is read-only' end
 if vim.fn.pumvisible()==1 then return 'Query changed; try again' end
 local changed={}
 local ok,err=pcall(function()
  for _,item in ipairs({{tx.query,tx.output},{tx.variables,tx.proposed_variables}}) do
   local s,text=unpack(item)
   if text~=s.text then
    -- Record before applying so even a failing multi-hunk application rolls back.
    changed[#changed+1]=s
    F.apply_final(s,text)
   end
  end
 end)
 if not ok then
  local rollback_ok=true
  for i=#changed,1,-1 do
   local s=changed[i]
   if table.concat(vim.api.nvim_buf_get_lines(s.buf,0,-1,false),'\n')~=s.text then
    local restored=pcall(vim.api.nvim_buf_call,s.buf,function() vim.cmd('silent undo') end)
    rollback_ok=rollback_ok and restored
   end
  end
  return (rollback_ok and 'Query update failed: ' or 'Query rollback failed: ')..tostring(err)
 end
 for _,s in ipairs(changed) do
  vim.b[s.buf].veloql_document=true
  local saved,save_err=_G.veloql_save_buffer(s.buf)
  if saved==false then S.format_status('Autosave: '..tostring(save_err)) end
 end
 _G.veloql_publish()
 return ''
end
function M.veloql_composer_jump(line,column,focus,path)
 local win=_G.veloql_query_window
 if not win or not vim.api.nvim_win_is_valid(win) then return end
 -- Only in the document Composer edits: never in a document held for a
 -- pending command, or one installed after this request was handed back.
 local b=type(path)=='string' and path~='' and vim.fn.bufnr(path) or -1
 if b<=0 or vim.api.nvim_win_get_buf(win)~=b then return end
 S.scroll_cursors[win]=nil
 if focus~=false then _G.veloql_focus_pane(win) end
 line=math.max(1,math.min(line,vim.api.nvim_buf_line_count(b)))
 local text=vim.api.nvim_buf_get_lines(b,line-1,line,false)[1] or ''
 vim.api.nvim_win_set_cursor(win,{line,math.min(column,#text)})
 vim.fn.win_execute(win,'noautocmd normal! zvzz')
 _G.veloql_publish()
end
function M.veloql_composer_reveal_change(before,after,old_line,path)
 local best,distance=nil,math.huge
 for _,hunk in ipairs(vim.text.diff(before..'\n',after..'\n',{result_type='indices',algorithm='histogram'})) do
  local first,last=hunk[1],hunk[1]+math.max(1,hunk[2])-1
  local gap=math.max(first-old_line,old_line-last,0)
  if gap<distance then best,distance=hunk,gap end
 end
 if best then _G.veloql_composer_jump(best[3]+(best[4]==0 and 1 or 0),0,false,path) end
end
return M
