local S=require('veloql.state')
local M={}
-- Preserve per-line indentation, blank lines and native selection endpoints.
-- Neovim's generic commenting operator uses common indentation and comments
-- blank lines, so this small policy retains VeloQL's existing line semantics.
local function execute_line_action(command,mode)
 local b=vim.api.nvim_get_current_buf()
 local cursor=vim.api.nvim_win_get_cursor(0)
 local first,last=cursor[1]-1,cursor[1]-1
 local selected=mode:match('^[vVsS]') or mode==string.char(22) or mode==string.char(19)
 local anchor=selected and vim.fn.getpos('v') or nil
 if anchor then first,last=math.min(first,anchor[2]-1),math.max(last,anchor[2]-1) end
 local lines=vim.api.nvim_buf_get_lines(b,first,last+1,false)
 local offset=0
 local column_changes={}
 if command=='comment' then
  local prefix=({graphql='#',jsonc='//'})[vim.bo[b].filetype]
  if not prefix then return end
  local escaped=vim.pesc(prefix)
  local remove=true
  for _,line in ipairs(lines) do
   if not line:match('^%s*$') and not line:match('^%s*'..escaped) then remove=false end
  end
  for i,line in ipairs(lines) do
   if not line:match('^%s*$') then
    lines[i]=remove and line:gsub('^(%s*)'..escaped..' ?', '%1',1) or line:gsub('^(%s*)','%1'..prefix..' ',1)
   end
   column_changes[first+i]=#lines[i]-#line
  end
  vim.api.nvim_buf_set_lines(b,first,last+1,false,lines)
 else
  local up=command:match('_up$')~=nil
  if command:match('^line_copy_') then
   local at=up and first or last+1
   offset=at-first
   vim.api.nvim_buf_set_lines(b,at,at,false,lines)
   vim.api.nvim_win_set_cursor(0,{at+1,cursor[2]})
  elseif up and first>0 then
   offset=-1
   local adjacent=vim.api.nvim_buf_get_lines(b,first-1,first,false)[1]
   table.insert(lines,adjacent)
   vim.api.nvim_buf_set_lines(b,first-1,last+1,false,lines)
   vim.api.nvim_win_set_cursor(0,{cursor[1]-1,cursor[2]})
  elseif not up and last+1<vim.api.nvim_buf_line_count(b) then
   offset=1
   local adjacent=vim.api.nvim_buf_get_lines(b,last+1,last+2,false)[1]
   table.insert(lines,1,adjacent)
   vim.api.nvim_buf_set_lines(b,first,last+2,false,lines)
   vim.api.nvim_win_set_cursor(0,{cursor[1]+1,cursor[2]})
  end
 end
 if selected then
  vim.cmd('normal! '..string.char(27))
  vim.api.nvim_win_set_cursor(0,{anchor[2]+offset,math.max(0,anchor[3]-1+(column_changes[anchor[2]] or 0))})
  local visual=(mode=='S' or mode=='V') and 'V' or ((mode==string.char(19) or mode==string.char(22)) and string.char(22) or 'v')
  vim.cmd('normal! '..visual)
  vim.api.nvim_win_set_cursor(0,{cursor[1]+offset,math.max(0,cursor[2]+(column_changes[cursor[1]] or 0))})
  if mode:match('^[sS]') or mode==string.char(19) then vim.cmd('normal! '..string.char(7)) end
 elseif command=='comment' then
  vim.api.nvim_win_set_cursor(0,{cursor[1],math.max(0,cursor[2]+(column_changes[cursor[1]] or 0))})
 end
end

-- Desktop actions reuse Neovim's engine and shipped selection/clipboard mappings.
-- The host owns configurable keys; native Vim mappings are untouched by default.
function M.veloql_execute(command,path)
 if not S.host_target(path) then return S.host_target_moved end
 if vim.b.veloql_readonly and not ({copy=true,select_all=true,left=true,right=true,up=true,down=true,word_left=true,word_right=true,select_left=true,select_right=true,select_up=true,select_down=true,select_word_left=true,select_word_right=true,home=true,['end']=true,top=true,bottom=true,select_home=true,select_end=true,select_top=true,select_bottom=true,page_up=true,page_down=true,line_select=true,dismiss=true,next_match=true,prev_match=true,clear_search=true,copy_response=true})[command] then return end
 local mode=vim.api.nvim_get_mode().mode
 -- Response y: the selection as copy does, else the whole buffer.
 if command=='copy_response' then
  if mode:match('^[vVsS]') or mode==string.char(22) or mode==string.char(19) then command='copy' else
   local text=table.concat(vim.api.nvim_buf_get_lines(0,0,-1,false),'\n')..'\n'
   vim.fn.setreg('"',text,'V');if vim.fn.has('clipboard')==1 then vim.fn.setreg('+',text,'V') end
   return ''
  end
 end
 if (command=='copy' or command=='cut') and not mode:match('^[vVsS]') and mode~=string.char(22) and mode~=string.char(19) then
  local row=vim.api.nvim_win_get_cursor(0)[1]-1;local line=vim.api.nvim_get_current_line()
  vim.fn.setreg('"',line..'\n','V');if vim.fn.has('clipboard')==1 then vim.fn.setreg('+',line..'\n','V') end
  if command=='cut' then vim.api.nvim_buf_set_lines(0,row,row+1,false,{}) end
  return ''
 end
 -- With a selection, copy and cut are the desktop keys. Every other desktop
 -- key is sent by the host as typed input (desktopKeys in editor_bindings.go).
 if command=='copy' or command=='cut' then
  vim.api.nvim_feedkeys(vim.api.nvim_replace_termcodes(command=='copy' and '<C-c>' or '<C-x>',true,false,true),'m',false)
  return ''
 end
 if command=='save' then vim.cmd('silent write')
 elseif command=='format' or command=='format_alt' or command=='format_linux' then _G.veloql_format(vim.api.nvim_buf_get_name(0)); if S.nonmodal and vim.bo.modifiable then vim.cmd('startinsert') end
 elseif command=='complete' or command=='complete_alt' or command=='complete_space' then if vim.api.nvim_get_mode().mode:sub(1,1)=='i' and not _G.veloql_complete_environment() then vim.lsp.completion.get() end
 elseif command=='hover' then vim.lsp.buf.hover({focusable=false})
 elseif command=='diagnostic' then vim.diagnostic.open_float({focusable=false})
 elseif command=='next_error' or command=='prev_error' then vim.diagnostic.jump({count=command=='next_error' and 1 or -1,float={focusable=false}})
 elseif command=='next_match' or command=='prev_match' then vim.fn.search(vim.fn.getreg('/'),command=='next_match' and 'w' or 'bw')
 elseif command=='clear_search' then
  -- Response Esc: end a selection and the search highlight, keep the pattern.
  if mode:match('^[vVsS]') or mode==string.char(22) or mode==string.char(19) then vim.cmd('normal! '..string.char(27)) end
  vim.v.hlsearch = 0 -- :nohlsearch has no effect inside a function
 elseif command=='line_select' then
  vim.cmd('stopinsert')
  vim.cmd('normal! '..string.char(27)..'gH')
 elseif command=='comment' or command:match('^line_move_') or command:match('^line_copy_') then
  execute_line_action(command,mode)
 end
 return ''
end
function M.veloql_text_action(action,value,replacement,path)
 if not S.host_target(path) then return S.host_target_moved end
 if vim.b.veloql_readonly and (action=='replace' or action=='rename') then return 'Response is read-only' end
 if action=='goto' then local row=tonumber(value);if not row or row<1 then return 'Enter a positive line number' end;vim.api.nvim_win_set_cursor(0,{math.min(math.floor(row),vim.api.nvim_buf_line_count(0)),0})
 elseif action=='rename' then
  local supported=false;for _,client in ipairs(vim.lsp.get_clients({bufnr=0})) do supported=supported or client:supports_method('textDocument/rename') end
  if not supported then return 'This language server does not support rename' end;vim.lsp.buf.rename(value)
 elseif action=='find' then if value=='' then return 'Enter text to find' end;local pattern='\\V'..value:gsub('\\','\\\\');vim.fn.setreg('/',pattern);vim.o.hlsearch=true;if vim.fn.search(pattern,'w')==0 then return 'No matches' end
 elseif action=='replace' then
  if value=='' then return 'Enter text to replace' end
  local lines=vim.api.nvim_buf_get_lines(0,0,-1,false);local count=0
  for i,line in ipairs(lines) do local out,pos={},1;while true do local a,b=line:find(value,pos,true);if not a then table.insert(out,line:sub(pos));break end;table.insert(out,line:sub(pos,a-1));table.insert(out,replacement);pos=b+1;count=count+1 end;lines[i]=table.concat(out) end
  if count==0 then return 'No matches' end;vim.api.nvim_buf_set_lines(0,0,-1,false,lines)
 end
 if S.nonmodal then local m=vim.api.nvim_get_mode().mode;if m:match('^[vVsS]') or m==string.char(19) or m==string.char(22) then vim.cmd('normal! '..string.char(27)) end;if vim.bo.modifiable then vim.cmd('startinsert') end end
 return ''
end
local custom_vim_maps={}
function M.veloql_apply_native_bindings(bindings)
 for i=#custom_vim_maps,1,-1 do local entry=custom_vim_maps[i];pcall(vim.keymap.del,entry.mode,entry.lhs);if entry.original and entry.original.lhs then vim.fn.mapset(entry.mode,false,entry.original) end end
 custom_vim_maps={}
 for _,entry in ipairs(bindings) do
  local function install(lhs,rhs)
   if lhs=='' then return end
   table.insert(custom_vim_maps,{mode=entry.mode,lhs=lhs,original=vim.fn.maparg(lhs,entry.mode,false,true)})
   vim.keymap.set(entry.mode,lhs,rhs,{noremap=true})
  end
  install(entry.old,'<Nop>');install(entry.key,entry.rhs)
 end
end
-- Ctrl+C in Response: copy the selection and report true, or report false
-- so the host runs Quit. Neovim answers, because only it knows the mode.
function M.veloql_copy_selection(path)
 if not S.host_target(path) then return false end
 local mode=vim.api.nvim_get_mode().mode
 if not (mode:match('^[vVsS]') or mode==string.char(22) or mode==string.char(19)) then return false end
 M.veloql_execute('copy',path)
 return true
end
-- Copy as cURL: text into the unnamed register and, when Neovim has a
-- clipboard provider, the system clipboard. Reports whether it reached it.
function M.veloql_copy_text(text)
 vim.fn.setreg('"',text,'v')
 if vim.fn.has('clipboard')==1 then vim.fn.setreg('+',text,'v');return true end
 return false
end
return M
