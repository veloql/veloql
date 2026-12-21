-- The editable documents' colors: a small tokenizer per language
-- in a decoration provider, run for the lines being drawn, in place of
-- Neovim's regex syntax. It reproduces what the stock GraphQL, JSON and JSONC
-- syntax files gave each byte, JSON's error warnings included, and
-- TestEditorTokensMatchStockSyntax compares the two byte by byte.
--
-- A line's tokens are a flat list of {start, end, group, literal} with
-- 0-based, end-exclusive byte columns; group false marks text the stock
-- syntax left uncolored but counted as a string (bracket pairing reads
-- literal). Each line starts from the state the line before left: open
-- brackets, a block string or comment, or an error that spans lines.
local M = {}
local byte, sub, find = string.byte, string.sub, string.find

local function add(t, s, e, group, literal)
  t[#t + 1] = s - 1; t[#t + 1] = e; t[#t + 1] = group; t[#t + 1] = literal or false
end
local function word_char(c, graphql)
  return c ~= nil and (c >= 48 and c <= 57 or c >= 65 and c <= 90 or c >= 97 and c <= 122 or c == 95 or c >= 128
    or graphql and (c == 36 or c == 64))
end
local function run_end(line, i, graphql)
  local j = i
  while word_char(byte(line, j + 1), graphql) do j = j + 1 end
  return j
end
-- The end of the number at i ('-' or a digit), tried longest first as Vim's
-- greedy pattern is; ok decides whether a candidate end is accepted.
local function number_end(line, i, graphql, ok)
  local s = byte(line, i) == 45 and i + 1 or i
  local d = byte(line, s)
  if not d or d < 48 or d > 57 or s > 1 and word_char(byte(line, s - 1), graphql) then return nil end
  local int = d == 48 and s or select(2, find(line, '^%d+', s))
  local frac = select(2, find(line, '^%.%d+', int + 1))
  local function exp(p) return select(2, find(line, '^[eE][-+]?%d+', p + 1)) end
  for _, e in ipairs({ frac and exp(frac) or false, frac or false, exp(int) or false, int }) do
    if e and not word_char(byte(line, e + 1), graphql) and ok(e) then return e end
  end
end

-- GraphQL (syntax/graphql.vim).
local structure = { enum = 'T', scalar = 'T', type = 'T', union = 'T', input = 'T', interface = 'T',
  subscription = 'T', implements = 'T', query = 'N', mutation = 'N', fragment = 'N', directive = 'D',
  extend = 'S', schema = 'F' }
local locations = {}
for word in ('QUERY MUTATION SUBSCRIPTION FIELD FRAGMENT_DEFINITION FRAGMENT_SPREAD INLINE_FRAGMENT '
  .. 'VARIABLE_DEFINITION SCHEMA SCALAR OBJECT FIELD_DEFINITION ARGUMENT_DEFINITION INTERFACE UNION ENUM '
  .. 'ENUM_VALUE INPUT_OBJECT INPUT_FIELD_DEFINITION'):gmatch('%S+') do locations[word] = true end
local meta = { __schema = true, __type = true, __typename = true }
local function is_type(w) return find(w, '^_*%u[%w_]*$') ~= nil end
local function is_name(w) return find(w, '^[%a_][%w_]*$') ~= nil end

-- A block string runs from i to its closing """; \""" does not close it.
local function block_string(t, line, i, from)
  local pos = from
  while true do
    local k = find(line, '"""', pos, true)
    if not k then add(t, i, #line, 'String', true); return nil end
    if k > 1 and byte(line, k - 1) == 92 then pos = k + 3
    else add(t, i, k + 2, 'String', true); return k + 3 end
  end
end

function M.graphql_line(line, state)
  local t, n = {}, #line
  local block, stack = sub(state, 1, 1) == 'b', sub(state, 2)
  local i, pending = 1, nil
  if block then
    local after = block_string(t, line, 1, 1)
    if not after then return t, state end
    block, i = false, after
  end
  while i <= n do
    local c = byte(line, i)
    if c == 32 or c == 9 then i = i + 1
    else
      local handled = false
      -- nextgroup with skipwhite: only these items, at the first non-blank.
      if pending then
        if word_char(c, true) then
          local j = run_end(line, i, true)
          local w = sub(line, i, j)
          local group, next
          if pending == 'N' and is_name(w) then group = 'Identifier'
          elseif pending == 'T' and is_type(w) then group = 'Type'
          elseif pending == 'D' and find(w, '^@[%a_][%w_]*$') then group = 'PreProc'
          elseif pending == 'S' and structure[w] then group, next = 'Structure', structure[w]
          elseif pending == 'K' and (w == 'repeatable' or w == 'on') then group, next = 'Keyword', w == 'on' and 'L' or 'K'
          elseif pending == 'L' and locations[w] then group = 'Special'
          elseif pending == 'L' and is_type(w) then group = 'Type' end
          if group then add(t, i, j, group); i, handled = j + 1, true end
          pending = next
        else
          pending = nil
        end
      end
      if not handled then
        local top = sub(stack, -1)
        if c == 35 then add(t, i, n, 'Comment', true); break
        elseif c == 34 then
          if sub(line, i, i + 2) == '"""' then
            local after = block_string(t, line, i, i + 3)
            if not after then return t, 'b' .. stack end
            i = after
          else
            local j = i + 1
            while j <= n do
              local ch = byte(line, j)
              if ch == 92 and (byte(line, j + 1) == 92 or byte(line, j + 1) == 34) then j = j + 2
              elseif ch == 34 then break
              else j = j + 1 end
            end
            j = math.min(j, n)
            add(t, i, j, 'String', true); i = j + 1
          end
        elseif sub(line, i, i + 2) == '...' then add(t, i, i + 2, 'Operator'); i = i + 3
        elseif c == 61 or c == 33 or c == 124 or c == 38 then add(t, i, i, 'Operator'); i = i + 1
        elseif c == 123 or c == 91 then add(t, i, i, 'Delimiter'); stack = stack .. string.char(c); i = i + 1
        elseif c == 125 or c == 93 then
          if top == (c == 125 and '{' or '[') then add(t, i, i, 'Delimiter'); stack = sub(stack, 1, -2) end
          i = i + 1
        elseif c == 45 or c >= 48 and c <= 57 then
          local e = number_end(line, i, true, function() return true end)
          if e then add(t, i, e, 'Number'); i = e + 1
          elseif c == 45 then i = i + 1
          else i = run_end(line, i, true) + 1 end
        elseif word_char(c, true) and not word_char(byte(line, i - 1), true) then
          local j = run_end(line, i, true)
          local w = sub(line, i, j)
          local group
          if w == 'true' or w == 'false' then group = 'Boolean'
          elseif w == 'null' then group = 'Keyword'
          elseif w == 'repeatable' then group, pending = 'Keyword', 'K'
          elseif w == 'on' then group, pending = 'Keyword', 'L'
          elseif structure[w] and stack == '' then group, pending = 'Structure', structure[w]
          elseif locations[w] or meta[w] then group = 'Special'
          elseif is_type(w) then group = 'Type'
          elseif is_name(w) or find(w, '^%$[%a_][%w_]*$') then group = 'Identifier'
          elseif top ~= '[' and find(w, '^@[%a_][%w_]*$') then group = 'PreProc' end
          if group then add(t, i, j, group) end
          i = j + 1
        else
          i = i + 1
        end
      end
    end
  end
  return t, (block and 'b' or '-') .. stack
end

-- JSON and JSONC (syntax/json.vim, syntax/jsonc.vim; JSONC without its
-- trailing-comma error, which VeloQL accepts).
local function blank(c) return c == 32 or c == 9 or c == 13 end
-- The first character at or after (r, col) that is not blank or a line break,
-- and whether any was skipped: Vim's [[:blank:]\r\n]* and \_s.
local function peek(src, r, col)
  local line, skipped = src(r), false
  for _ = 1, 200 do
    if not line then return nil, r, col, skipped end
    local k = find(line, '[^ \t\r]', col)
    if k then return byte(line, k), r, k, skipped or k > col end
    skipped, r, col = true, r + 1, 1
    line = src(r)
  end
end
local closers = { [44] = true, [125] = true, [93] = true }
-- Candidate ends of the string at i, farthest first: "\([^"]\|\\\"\)\+" may
-- end at any quote it reaches, and it reaches past a quote only through \".
local function string_ends(line, i)
  local ends, j = {}, i + 1
  while true do
    local k = find(line, '"', j, true)
    if not k then break end
    if k > i + 1 then table.insert(ends, 1, k) end
    if k == i + 1 or byte(line, k - 1) ~= 92 then break end
    j = k + 1
  end
  return ends
end
-- JSONC: a string followed by line comments, then a closing bracket.
local function comment_then_closer(src, r, col)
  local line = src(r)
  local c = byte(line, col)
  if c == 125 or c == 93 then return true end
  for _ = 1, 200 do
    local ch, r2, c2 = peek(src, r, col)
    if not ch then return false end
    local text = src(r2)
    if sub(text, c2, c2 + 1) ~= '//' then return false end
    if find(text, '[}%]]', c2 + 2) then return true end
    local next_ch = peek(src, r2 + 1, 1)
    if next_ch == 125 or next_ch == 93 then return true end
    r, col = r2 + 1, 1
  end
  return false
end
-- JSONC: a string followed by a block comment, then a closing bracket.
local function block_then_closer(src, r, col)
  local ch, r2, c2 = peek(src, r, col)
  if not ch then return false end
  local text = src(r2)
  if sub(text, c2, c2 + 1) ~= '/*' then return false end
  local pos = c2 + 2
  for _ = 1, 200 do
    if not text then return false end
    local k = find(text, '*/', pos, true)
    if k then
      local after = peek(src, r2, k + 2)
      if after == 125 or after == 93 then return true end
      pos = k + 1
    else
      r2, pos = r2 + 1, 1
      text = src(r2)
    end
  end
  return false
end
local todo = { FIXME = true, NOTE = true, TBD = true, TODO = true, XXX = true }
local function comment(t, line, s, e)
  local i, from = s, s
  while i <= e do
    if word_char(byte(line, i)) and not word_char(byte(line, i - 1)) then
      local j = math.min(run_end(line, i), e)
      if todo[sub(line, i, j)] and not word_char(byte(line, j + 1)) then
        if i > from then add(t, from, i - 1, 'Comment', true) end
        add(t, i, j, 'Todo', true)
        from = j + 1
      end
      i = j + 1
    else
      i = i + 1
    end
  end
  if e >= from then add(t, from, e, 'Comment', true) end
end
-- The string match from i to e: quotes, then the jsonString region inside it,
-- which ends at the first quote its skip pattern does not consume.
local function string_value(t, line, i, e)
  add(t, i, i, false, true)
  local k, from = i + 1, i + 1
  while k < e do
    local c = byte(line, k)
    if c == 92 then
      local d = byte(line, k + 1)
      local last = (d == 34 or d == 92 or d == 47 or d == 98 or d == 102 or d == 110 or d == 114 or d == 116) and k + 1
        or d == 117 and find(line, '^%x%x%x%x', k + 2) and k + 5
      if last and last < e then
        if k > from then add(t, from, k - 1, 'String', true) end
        add(t, k, last, 'Special', true)
        k, from = last + 1, last + 1
      elseif d == 92 or d == 34 then k = k + 2
      else k = k + 1 end
    elseif c == 34 then break
    else k = k + 1 end
  end
  if k > from then add(t, from, math.min(k, e) - 1, 'String', true) end
  if k < e then add(t, k, k, false, true); add(t, k + 1, e, false, true)
  else add(t, e, e, false, true) end
end

-- A multi-line error over blanks and line breaks continues on the next line:
-- q ends before a quote, b before {, t through a closing bracket (the
-- trailing comma's), c is a JSONC block comment.
function M.json_line(src, r, state, jsonc)
  local line = src(r)
  local t, n = {}, #line
  local cont, stack = sub(state, 1, 1), sub(state, 2)
  local i = 1
  if cont == 'c' then
    local k = find(line, '*/', 1, true)
    if not k then comment(t, line, 1, n); return t, state end
    comment(t, line, 1, k + 1); i = k + 2
  elseif cont ~= '-' then
    local k = find(line, '[^ \t\r]')
    if not k then
      if n > 0 then add(t, 1, n, 'Error') end
      return t, state
    end
    if k > 1 then add(t, 1, k - 1, 'Error') end
    i = k
    if cont == 't' and (byte(line, k) == 125 or byte(line, k) == 93) then add(t, k, k, 'Error'); i = k + 1 end
  end
  -- An error over blanks from s to the character at (r2, c2), which it ends
  -- before (or, with through, includes). Returns where scanning resumes on
  -- this line, or nil with the state for the next line.
  local function span(s, r2, c2, kind, through, started)
    if r2 == r then
      local e = through and c2 or c2 - 1
      if e >= s then add(t, s, e, 'Error') end
      return e + 1
    end
    -- Vim tries no match at a line's end, so one starting there never fires.
    if s > n and not started then return s end
    if s <= n then add(t, s, n, 'Error') end
    return nil, kind
  end
  local close_quote
  while i <= n do
    local c = byte(line, i)
    local top = sub(stack, -1)
    local nxt = byte(line, i + 1)
    local resume, carry
    local before = #t
    if c == 47 and jsonc and nxt == 47 then comment(t, line, i, n); break
    elseif c == 47 and jsonc and nxt == 42 then
      local k = find(line, '*/', i + 2, true)
      if not k then comment(t, line, i, n); return t, 'c' .. stack end
      comment(t, line, i, k + 1); resume = k + 2
    elseif c == 47 and not jsonc and nxt == 42 or c == 42 and not jsonc and nxt == 47 then add(t, i, i + 1, 'Error'); resume = i + 2
    elseif c == 47 and not jsonc and nxt == 47 then add(t, i, n, 'Error'); break
    elseif c == 34 then
      local ends, matched = string_ends(line, i), nil
      if jsonc then
        for _, e in ipairs(ends) do
          if comment_then_closer(src, r, e + 1) or block_then_closer(src, r, e + 1) then matched = e; break end
        end
      end
      if matched then string_value(t, line, i, matched); resume = matched + 1
      else
        local ch, r2, c2, skipped = peek(src, r, i + 1)
        if ch == 34 and skipped then
          resume, carry = span(i + 1, r2, c2, 'q')
        elseif sub(line, i, i + 2) == '"""' then add(t, i, i + 2, 'Error'); resume = i + 3
        else
          for _, e in ipairs(ends) do
            if closers[peek(src, r, e + 1)] then matched = e; break end
          end
          if matched then string_value(t, line, i, matched); resume = matched + 1
          else
            for _, e in ipairs(ends) do
              if peek(src, r, e + 1) == 58 then matched = e; break end
            end
            if matched then
              add(t, i, i, false, true); add(t, i + 1, matched - 1, 'Label', true); add(t, matched, matched, false, true)
              resume = matched + 1
            elseif byte(line, i + 1) == 34 then
              -- An empty string: stock syntax leaves it uncolored, but it is
              -- a string, so brackets typed between its quotes stay literal.
              add(t, i, i, false, true); resume, close_quote = i + 1, i + 1
            else resume = i + 1 end
          end
        end
      end
    elseif c == 39 then
      local j = i + 1
      while j <= n and byte(line, j) ~= 39 do
        local ch = byte(line, j)
        j = j + ((ch == 92 and (byte(line, j + 1) == 92 or byte(line, j + 1) == 34)) and 2 or 1)
      end
      if j <= n then add(t, i, j, 'Error', true); resume = j + 1 else resume = i + 1 end
    elseif c == 44 then
      local ch, r2, c2 = peek(src, r, i + 1)
      if not jsonc and (ch == 125 or ch == 93) then resume, carry = span(i, r2, c2, 't', true)
      else resume = i + 1 end
    elseif c == 59 then add(t, i, i, 'Error'); resume = i + 1
    elseif c == 123 or c == 91 then add(t, i, i, 'Delimiter'); stack = stack .. string.char(c); resume = i + 1
    elseif c == 125 or c == 93 then
      local ch, r2, c2, skipped = peek(src, r, i + 1)
      local quote, brace = skipped and ch == 34, skipped and ch == 123 and c == 125
      if top == (c == 125 and '{' or '[') and not quote and not brace then
        add(t, i, i, 'Delimiter'); stack = sub(stack, 1, -2); resume = i + 1
      elseif quote or brace then
        resume, carry = span(i, r2, c2, quote and 'q' or 'b')
      else resume = i + 1 end
    elseif c == 45 or c >= 48 and c <= 57 then
      local ch, r2, c2, skipped = peek(src, r, i + 1)
      if c ~= 45 and ch == 34 and skipped then
        resume, carry = span(i + 1, r2, c2, 'q')
      else
        local s = c == 45 and i + 1 or i
        local e = byte(line, s) == 48 and not word_char(byte(line, s - 1)) and s > 0
          and find(line, '^0%d%.%d*', s) and select(2, find(line, '^0%d%.%d*', s))
        if e and (c ~= 45 or s == i + 1) and not word_char(byte(line, e + 1)) and (s == 1 or not word_char(byte(line, s - 1))) then
          add(t, i, e, 'Error'); resume = e + 1
        else
          e = number_end(line, i, false, function(e2) return closers[peek(src, r, e2 + 1)] end)
          if e then add(t, i, e, 'Number'); resume = e + 1 else resume = i + 1 end
        end
      end
    elseif c == 46 and find(sub(line, 1, i - 1), ':[ \t]*$') and find(line, '^%.%d', i) then
      local e = select(2, find(line, '^%.%d+', i))
      add(t, i, e, 'Error'); resume = e + 1
    elseif word_char(c) then
      local at_word = not word_char(byte(line, i - 1))
      local j = at_word and run_end(line, i) or nil
      local w = j and sub(line, i, j)
      local L = sub(line, i, i + 3) == 'true' and 4 or sub(line, i, i + 4) == 'false' and 5 or nil
      if w == 'null' then add(t, i, j, 'Function'); resume = j + 1
      elseif L then
        local ch, r2, c2, skipped = peek(src, r, i + L)
        if ch == 34 and skipped then
          add(t, i, i + L - 1, 'Error')
          resume, carry = span(i + L, r2, c2, 'q', false, true)
        else add(t, i, i + L - 1, 'Boolean'); resume = i + L end
      elseif w and find(w, '^%a%w*$') then add(t, i, j, 'Error'); resume = j + 1
      else resume = i + 1 end
    else
      resume = i + 1
    end
    -- An empty string's closing quote is literal too, unless its own match
    -- (a missing comma after it) took it.
    if close_quote == i then
      if #t == before or t[before + 1] > i - 1 then
        for k, v in ipairs({ i - 1, i, false, true }) do table.insert(t, before + k, v) end
      end
      close_quote = nil
    end
    if not resume then return t, carry .. stack end
    i = resume
  end
  return t, '-' .. stack
end

-- Every line's tokens of a whole document, from its first line (the tests).
function M.document(language, lines)
  local src = function(r) return lines[r] end
  local out, state = {}, language == 'graphql' and '-' or '-'
  for r = 1, #lines do
    if language == 'graphql' then out[r], state = M.graphql_line(lines[r], state)
    else out[r], state = M.json_line(src, r, state, language == 'jsonc') end
  end
  return out
end

-- The decoration provider: per buffer, the start state of each line up to
-- known, and a bounded cache of tokenized lines. An edit invalidates from its
-- first line (in JSON from the line before it, whose errors look ahead).
local ns = vim.api.nvim_create_namespace('veloql-tokens')
local buffers = {}
local cache_rows, sync_rows = 4096, 500
local function source(buf)
  return function(r) return vim.api.nvim_buf_get_lines(buf, r - 1, r, false)[1] end
end
local function tokenize(b, buf, r)
  local src = source(buf)
  if b.known < r then
    if r - b.known > sync_rows then b.known, b.states[r - sync_rows] = r - sync_rows, '-' end
    for x = b.known, r - 1 do
      local t, after
      if b.language == 'graphql' then t, after = M.graphql_line(src(x) or '', b.states[x])
      else t, after = M.json_line(src, x, b.states[x], b.language == 'jsonc') end
      b.states[x + 1] = after
      if b.count < cache_rows and not b.tokens[x] then b.tokens[x] = t; b.count = b.count + 1 end
    end
    b.known = r
  end
  local t = b.tokens[r]
  if t then return t end
  if b.language == 'graphql' then t = M.graphql_line(src(r) or '', b.states[r])
  else t = M.json_line(src, r, b.states[r], b.language == 'jsonc') end
  if b.count >= cache_rows then b.tokens, b.count = {}, 0 end
  b.tokens[r], b.count = t, b.count + 1
  return t
end
local function invalidate(b, from)
  if from < b.known then b.known = math.max(1, from) end
  for r in pairs(b.tokens) do
    if r >= from then b.tokens[r] = nil; b.count = b.count - 1 end
  end
end

function M.attach(buf, language)
  local b = buffers[buf]
  if b and b.language == language then return end
  b = { language = language, states = { '-' }, known = 1, tokens = {}, count = 0 }
  buffers[buf] = b
  vim.api.nvim_buf_attach(buf, false, {
    on_lines = function(_, bufnr, _, first)
      local current = buffers[bufnr]
      if current ~= b then return true end
      local from = first + 1
      if b.language ~= 'graphql' then
        -- The nearest line above with text: its errors look past blank lines.
        while from > 1 do
          from = from - 1
          local text = vim.api.nvim_buf_get_lines(bufnr, from - 1, from, false)[1]
          if text and find(text, '%S') then break end
        end
      end
      invalidate(b, from)
    end,
    on_reload = function(_, bufnr) if buffers[bufnr] == b then invalidate(b, 1) end end,
    on_detach = function(_, bufnr) if buffers[bufnr] == b then buffers[bufnr] = nil end end,
  })
end

-- The token at (row, col), both 1-based: its group ('' when uncolored) and
-- whether it is inside a string or a comment (brackets typed there stay
-- literal).
function M.at(buf, row, col)
  if buf == 0 then buf = vim.api.nvim_get_current_buf() end
  local b = buffers[buf]
  if not b then return '', false end
  local t = tokenize(b, buf, row)
  for k = 1, #t, 4 do
    if col > t[k] and col <= t[k + 1] then return t[k + 2] or '', t[k + 3] end
  end
  return '', false
end
function M.literal(buf, row, col) return select(2, M.at(buf, row, col)) end

vim.api.nvim_set_decoration_provider(ns, {
  on_win = function(_, _, buf) return buffers[buf] ~= nil end,
  on_line = function(_, _, buf, row)
    local b = buffers[buf]
    if not b then return end
    local t = tokenize(b, buf, row + 1)
    for k = 1, #t, 4 do
      local group = t[k + 2]
      if group and t[k + 1] > t[k] then
        vim.api.nvim_buf_set_extmark(buf, ns, row, t[k], { end_col = t[k + 1], hl_group = group, ephemeral = true, priority = 100 })
      end
    end
  end,
})
vim.api.nvim_create_autocmd({ 'BufUnload', 'BufWipeout' }, { callback = function(ev) buffers[ev.buf] = nil end })

return M
