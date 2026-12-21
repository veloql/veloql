-- The Response viewer, loaded with the first response pane.
local M={}
-- The Response viewer. Go stores the body pretty-printed
-- (internal/viewer) and veloql_stage_response loads that file natively with
-- no filetype or syntax. A decoration provider colors only the lines being
-- drawn, from a per-line token cache: a pretty-printed JSON token never spans
-- lines and the buffer never changes, so no line is tokenized twice while it
-- stays cached. The HTTP view is the same buffer with the status and header
-- lines drawn above it as virtual lines, uncolored as before.
local response_ns=vim.api.nvim_create_namespace('veloql-response')
local response_head_ns=vim.api.nvim_create_namespace('veloql-response-head')
-- Buffers the provider colors: JSON bodies shown in the JSON view.
local response_colored={}
-- Per buffer, row -> flat {start, end, group, ...} with 0-based byte columns.
local response_tokens={}
local response_cached={}
-- A whole 16 MiB response is about 800,000 lines; bound the cache instead of
-- keeping a token list per line ever drawn. Retokenizing a line is cheap.
local response_cache_rows=4096
local byte,find=string.byte,string.find
local function json_line_tokens(line)
 local t,n,i={},#line,1
 local function add(s,e,group) t[#t+1]=s;t[#t+1]=e;t[#t+1]=group end
 while i<=n do
  local c=byte(line,i)
  if c==34 then
   -- Content runs from i+1 to the closing quote j; escapes are Special.
   local j,escapes=i+1,nil
   while true do
    local k=find(line,'[\\"]',j)
    if not k then j=n+1;break end
    if byte(line,k)==34 then j=k;break end
    local last=byte(line,k+1)==117 and k+5 or k+1
    escapes=escapes or {}
    escapes[#escapes+1]=k;escapes[#escapes+1]=math.min(last,n)
    j=last+1
   end
   local after=find(line,'[^ \t]',j+1)
   if after and byte(line,after)==58 then
    if j>i+1 then add(i,j-1,'Label') end
   else
    if j>i+1 then add(i,j-1,'String') end
    for e=1,#(escapes or {}),2 do add(escapes[e]-1,escapes[e+1],'Special') end
   end
   i=j+1
  elseif c==123 or c==125 or c==91 or c==93 then
   add(i-1,i,'Delimiter');i=i+1
  elseif c==45 or c>=48 and c<=57 then
   local _,e=find(line,'^-?[%d.eE+-]+',i)
   e=e or i
   add(i-1,e,'Number');i=e+1
  elseif c==116 and find(line,'^true',i) then add(i-1,i+3,'Boolean');i=i+4
  elseif c==102 and find(line,'^false',i) then add(i-1,i+4,'Boolean');i=i+5
  elseif c==110 and find(line,'^null',i) then add(i-1,i+3,'Function');i=i+4
  else
   i=(find(line,'[^ \t:,]',i+1) or n+1)
  end
 end
 return t
end
M.veloql_json_line_tokens=json_line_tokens
vim.api.nvim_set_decoration_provider(response_ns,{
 on_win=function(_,_,buf) return response_colored[buf]==true end,
 on_line=function(_,_,buf,row)
  local cache=response_tokens[buf]
  if not cache then cache={};response_tokens[buf]=cache;response_cached[buf]=0 end
  local t=cache[row]
  if not t then
   if response_cached[buf]>=response_cache_rows then cache={};response_tokens[buf]=cache;response_cached[buf]=0 end
   t=json_line_tokens(vim.api.nvim_buf_get_lines(buf,row,row+1,false)[1] or '')
   cache[row]=t;response_cached[buf]=response_cached[buf]+1
  end
  for k=1,#t,3 do
   local group=t[k+2]
   vim.api.nvim_buf_set_extmark(buf,response_ns,row,t[k],{end_col=t[k+1],hl_group=group,ephemeral=true,priority=group=='Special' and 101 or 100})
  end
 end,
})
vim.api.nvim_create_autocmd({'BufUnload','BufWipeout'},{callback=function(ev)
 response_colored[ev.buf],response_tokens[ev.buf],response_cached[ev.buf]=nil,nil,nil
end})
-- show_response selects the view of a staged Response buffer in its window:
-- config.filetype is the view (json or http). The buffer's stored metadata
-- holds the status and header lines and whether the body is not JSON.
function M.show(b,win,config)
 vim.bo[b].syntax=''
 local http=config.filetype=='http'
 local meta=vim.b[b].veloql_response or {head={},raw=false}
 response_colored[b]=vim.b[b].veloql_response~=nil and not http and not meta.raw or nil
 vim.api.nvim_buf_clear_namespace(b,response_head_ns,0,-1)
 local lines={}
 if http then
  for _,line in ipairs(meta.head) do lines[#lines+1]={{line,'Normal'}} end
  if #lines>0 then lines[#lines+1]={{'','Normal'}} end
 elseif meta.raw then
  lines[1]={{'Not JSON; shown as received.','Comment'}}
 end
 if #lines>0 then
  vim.api.nvim_buf_set_extmark(b,response_head_ns,0,0,{virt_lines=lines,virt_lines_above=true})
 end
 -- Lines above the first buffer line show only as filler at the top of the
 -- window; reveal them while the view is at the top.
 vim.api.nvim_win_call(win,function()
  local view=vim.fn.winsaveview()
  if view.topline==1 then vim.fn.winrestview({topfill=#lines}) end
 end)
end
return M
