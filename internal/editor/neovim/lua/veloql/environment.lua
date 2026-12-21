local S=require('veloql.state')
local M={}
-- Resolution previews are display-only extmarks. They never enter saved JSON,
-- undo history, request payloads or language-server document contents.
local environment_preview_ns=vim.api.nvim_create_namespace('veloql-environment-preview')
local environment_preview={enabled=false,values={},problem='',dir=''}
local function preview_text(value)
 local limit=48
 if vim.fn.strdisplaywidth(value)<=limit then return value end
 local n=vim.fn.strchars(value)
 while n>0 and vim.fn.strdisplaywidth(vim.fn.strcharpart(value,0,n))>limit-1 do n=n-1 end
 return vim.fn.strcharpart(value,0,n)..'…'
end
function M.veloql_update_environment_preview(b)
 if not vim.api.nvim_buf_is_valid(b) or not vim.api.nvim_buf_is_loaded(b) then return end
 vim.api.nvim_buf_clear_namespace(b,environment_preview_ns,0,-1)
 if not environment_preview.enabled or not (vim.b[b].veloql_variables or vim.b[b].veloql_headers) then return end
 local dir=vim.fs.dirname(vim.api.nvim_buf_get_name(b))
 dir=vim.uv.fs_realpath(dir) or dir
 if dir~=environment_preview.dir then return end
 if (vim.b[b].veloql_variables and environment_preview.focus=='variables') or (vim.b[b].veloql_headers and environment_preview.focus=='headers') then return end
 local lines=vim.api.nvim_buf_get_lines(b,0,-1,false)
 local text=table.concat(lines,'\n')
 local starts={1}
 for _,line in ipairs(lines) do starts[#starts+1]=starts[#starts]+#line+1 end
 local cursor,row=1,1
 -- Scan string tokens so object keys (which are never interpolated) get no
 -- annotation. Partial documents remain editable and can still show values.
 while cursor<=#text do
  local first=text:find('"',cursor,true)
  if not first then break end
  local last,escape=first+1,false
  while last<=#text do
   local c=text:sub(last,last)
   if escape then escape=false
   elseif c=='\\' then escape=true
   elseif c=='"' then break end
   last=last+1
  end
  local key_token=text:sub(last+1):match('^%s*:')
  if not key_token then
   local content=text:sub(first+1,last-1)
   local annotations={}
   local at=1
   while at<=#content do
    local left,right,key=content:find('{{%s*([^{}]-)%s*}}',at)
    if not left then break end
    if key~='' then
     local ok,decoded=pcall(vim.json.decode,'"'..key..'"')
     if ok then key=decoded end
     local value=environment_preview.values[key]
     local kind=(_G.veloql_environment_types or {})[key]
     local text_context=vim.b[b].veloql_headers or left~=1 or right~=#content
     local failed=value==nil or environment_preview.problem~=''
     if value and text_context then
      if kind=='object' or kind=='array' or kind=='null' then value='<not valid in text>';failed=true
      elseif kind=='number' or kind=='boolean' then value=vim.json.encode(value) end
     end
     if environment_preview.problem~='' then value='<environment unavailable>'
     elseif value==nil then value='<missing>' end
     table.insert(annotations,{' = '..preview_text(value),failed and 'DiagnosticVirtualTextError' or 'Comment'})
    end
    at=right+1
   end
   if #annotations>0 then
    -- Place every annotation after the complete string token. Inserting it
    -- at the reference's closing braces splits the source's closing quote
    -- from its value and makes string previews look like malformed JSON.
    local absolute=math.min(last,#text)
    while starts[row+1] and starts[row+1]<=absolute do row=row+1 end
    vim.api.nvim_buf_set_extmark(b,environment_preview_ns,row-1,absolute-starts[row]+1,{
     virt_text=annotations,virt_text_pos='inline',hl_mode='combine',right_gravity=false,strict=false,
    })
   end
  end
  cursor=last+1
 end
end
function M.veloql_set_environment_context(types,values,enabled,problem,dir,focus)
 _G.veloql_environment_types=types
 environment_preview={enabled=enabled,values=values or {},problem=problem or '',dir=vim.uv.fs_realpath(dir) or dir,focus=focus}
 for _,b in ipairs(vim.api.nvim_list_bufs()) do
  if vim.b[b].veloql_variables or vim.b[b].veloql_headers then _G.veloql_update_environment_preview(b) end
 end
end
-- Environment references use native completion in JSON inputs. Keep the
-- document valid JSON; a whole string reference gets its native type on Send.
function M.veloql_complete_environment()
 if not (vim.b.veloql_variables or vim.b.veloql_headers) or vim.api.nvim_get_mode().mode:sub(1,1)~='i' then return false end
 local pos=vim.api.nvim_win_get_cursor(0)
 local line=vim.api.nvim_get_current_line()
 local before=line:sub(1,pos[2])
 local first,prefix=before:match('(){{%s*([^{}]*)$')
 if not first then return false end
 local matches={}
 for name,kind in pairs(_G.veloql_environment_types or {}) do
  if name:sub(1,#prefix)==prefix and (vim.b.veloql_variables or kind=='string' or kind=='number' or kind=='boolean') then
   local ending=line:sub(pos[2]+1):match('^}}') and '' or '}}'
   table.insert(matches,{word='{{'..name..ending,abbr=name,menu=kind,dup=0,icase=0})
  end
 end
 table.sort(matches,function(a,b)return a.abbr<b.abbr end)
 if #matches>0 then vim.fn.complete(first,matches) end
 return true
end
return M
