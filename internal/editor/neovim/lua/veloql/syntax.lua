-- Indentation, loaded when a document first needs it.
local M={}
-- veloql_indent indents a line one level past the previous one after an
-- unclosed bracket there, and a line that starts with a closing bracket one
-- level less. Brackets in strings and comments do not count.
local function bracket_balance(line, comment)
  local balance, i, n = 0, 1, #line
  while i <= n do
    local c = line:sub(i,i)
    if c == '"' then
      i = i + 1
      while i <= n and line:sub(i,i) ~= '"' do
        if line:sub(i,i) == '\\' then i = i + 1 end
        i = i + 1
      end
    elseif comment and line:sub(i, i+#comment-1) == comment then
      break
    elseif c == '{' or c == '[' or c == '(' then
      balance = balance + 1
    elseif c == '}' or c == ']' or c == ')' then
      balance = balance - 1
    end
    i = i + 1
  end
  return balance
end
function M.veloql_indent()
  local lnum = vim.v.lnum
  local prev = vim.fn.prevnonblank(lnum-1)
  if prev == 0 then return 0 end
  local comment = ({graphql='#', jsonc='//'})[vim.bo.filetype]
  local previous = vim.fn.getline(prev)
  local indent, width = vim.fn.indent(prev), vim.fn.shiftwidth()
  local balance = bracket_balance(previous, comment)
  if balance > 0 then
    indent = indent + width
  elseif balance < 0 and not previous:match('^%s*[%]})]') then
    indent = indent - width
  end
  if vim.fn.getline(lnum):match('^%s*[%]})]') then indent = indent - width end
  return math.max(0, indent)
end
return M
