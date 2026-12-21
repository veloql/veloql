local S=require('veloql.state')
local F=require('veloql.format')
-- The host language service and Neovim's client for it, started
-- with the first GraphQL document.
local M={}
-- The language service runs in the host. Neovim's own LSP client talks to it
-- through this in-process transport. Every message is a notification
-- (veloql_lsp), so messages reach the host in order and Neovim never waits
-- on it: a request waiting in Neovim can have another nested in it (a call
-- from the host runs during the wait), and Neovim closes the channel when the
-- host answers them out of order. The host answers a request with
-- veloql_lsp_reply and pushes diagnostics with veloql_lsp_notify, both calls
-- it queues like any other.
local lsp_transports,lsp_transport_sequence={},0
local lsp_json={luanil={object=true,array=true}}
function M.veloql_lsp_notify(key,method,params)
 local t=lsp_transports[key]
 if t then t.dispatchers.notification(method,vim.json.decode(params,lsp_json)) end
end
function M.veloql_lsp_reply(key,id,answer)
 local t=lsp_transports[key]
 local pending=t and t.pending[id]
 if not pending then return end
 t.pending[id]=nil
 local decoded=vim.json.decode(answer,lsp_json)
 if pending.notify_reply then pending.notify_reply(id) end
 pending.callback(decoded.error,decoded.result)
end
local function host_language_service(dispatchers)
 lsp_transport_sequence=lsp_transport_sequence+1
 local key,closing,last_id=lsp_transport_sequence,false,0
 local transport={dispatchers=dispatchers,pending={}}
 lsp_transports[key]=transport
 -- id 0 asks for no answer.
 local function send(id,method,params)
  return pcall(vim.rpcnotify,vim.g.veloql_channel,'veloql_lsp',key,id,method,vim.json.encode(params==nil and vim.empty_dict() or params))
 end
 local function close(signal)
  if closing then return end
  closing=true;lsp_transports[key]=nil
  vim.schedule(function() dispatchers.on_exit(0,signal) end)
 end
 return {
  request=function(method,params,callback,notify_reply_callback)
   if closing then return false end
   last_id=last_id+1
   local id=last_id
   transport.pending[id]={callback=callback,notify_reply=notify_reply_callback}
   local ok,err=send(id,method,params)
   if not ok then
    transport.pending[id]=nil
    vim.schedule(function()
     if notify_reply_callback then notify_reply_callback(id) end
     callback({code=vim.lsp.protocol.ErrorCodes.InternalError,message=tostring(err)},nil)
    end)
   end
   return true,id
  end,
  notify=function(method,params)
   if closing then return false end
   send(0,method,params)
   if method=='exit' then close(0) end
   return true
  end,
  is_closing=function() return closing end,
  terminate=function()
   if closing then return end
   send(0,'exit');close(15)
  end,
 }
end

function M.veloql_start(buf)
 if not vim.g.veloql_language_service or not vim.g.veloql_channel then return end
 if vim.bo[buf].filetype~='graphql' then return end
  local project=vim.fs.dirname(vim.api.nvim_buf_get_name(buf))
  if vim.fn.filereadable(project..'/.graphqlrc.json')~=1 then project=S.root end
  S.query_clients[buf]=vim.lsp.start({
    name = 'veloql-graphql', cmd = host_language_service,
    -- VeloQL owns immutable session schemas; avoid watching the whole repo.
    capabilities = { workspace = { didChangeWatchedFiles = { dynamicRegistration = false } } },
    root_dir = project,
    on_attach = function(client, b)
      -- The language service asks for the VS Code command after an argument name.
      -- Handle it locally rather than displaying an unsupported-command prompt.
      client.commands['editor.action.triggerSuggest'] = function()
        vim.schedule(function()
          if vim.api.nvim_get_mode().mode:sub(1, 1) == 'i' then vim.lsp.completion.get() end
        end)
      end
      -- A cancelled response can still arrive. Never apply it to another tab,
      -- document content, caret position or a newer completion request.
      if not client._veloql_completion_guard then
        client._veloql_completion_guard = true
        local request, generations = client.request, {}
        client.request = function(self, method, params, handler, bufnr)
          if method == 'textDocument/completion' and handler then
            local buffer = bufnr or vim.api.nvim_get_current_buf()
            local invoked=not params.context or params.context.triggerKind==vim.lsp.protocol.CompletionTriggerKind.Invoked
            if S.completion_dismissed[buffer] and not invoked then return false end
            if invoked then S.completion_dismissed[buffer]=nil end
            local epoch=S.completion_epochs[buffer]
            -- Content, not changedtick: a save moves the tick without an edit,
            -- and autosave can land between a request and its reply.
            local content = F.query_content_version(buffer)
            local cursor = vim.api.nvim_win_get_cursor(0)
            generations[buffer] = (generations[buffer] or 0) + 1
            local generation, callback = generations[buffer], handler
            handler = function(err, result, ...)
              if not vim.api.nvim_buf_is_valid(buffer) or vim.api.nvim_get_current_buf() ~= buffer
                or F.query_content_version(buffer) ~= content
                or generations[buffer] ~= generation
                or S.completion_epochs[buffer] ~= epoch
                or not vim.deep_equal(vim.api.nvim_win_get_cursor(0), cursor) then return end
              local suffix = vim.api.nvim_get_current_line():sub(cursor[2] + 1):match('^[%w_]+')
              if suffix and type(result) == 'table' then
                for _, item in ipairs(result.items or result) do item._veloql_suffix = suffix end
              end
              callback(err, result, ...)
            end
          end
          return request(self, method, params, handler, bufnr)
        end
      end
      -- Built-in Neovim completion, without a plugin manager or download step.
      -- Punctuation trigger characters alone do not open completion while typing
      -- ordinary field names. Use the builtin adaptive request debounce.
      local provider = client.server_capabilities.completionProvider
      if provider then
        -- A member-access dot is not GraphQL syntax. Graphox advertised it, and
        -- triggering there offered argument names that inserted as `.filter`.
        local triggers = vim.tbl_filter(function(char) return char ~= '.' end,
          provider.triggerCharacters or {})
        for char in ('abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_'):gmatch('.') do
          if not vim.tbl_contains(triggers, char) then table.insert(triggers, char) end
        end
        provider.triggerCharacters = triggers
      end
      vim.lsp.completion.enable(true, client.id, b, { autotrigger = true, commit_characters = false,
        cmp = function(a, other)
          local function sort_key(item)
            return vim.tbl_get(item, 'user_data', 'nvim', 'lsp', 'completion_item', 'sortText') or item.word
          end
          local ka, kb = sort_key(a), sort_key(other)
          local na, nb = tonumber(ka:match('^%d+')), tonumber(kb:match('^%d+'))
          if na and nb and na ~= nb then return na < nb end
          return ka == kb and a.word < other.word or ka < kb
        end,
      })
      vim.keymap.set('i', '<C-Space>', vim.lsp.completion.get, { buffer = b })
      vim.keymap.set('i', '<C-@>', vim.lsp.completion.get, { buffer = b })
      vim.schedule(_G.veloql_publish)
    end,
  }, { bufnr = buf })
end
function M.veloql_schema_updated(query_path)
 local b=vim.fn.bufnr(query_path)
 if b<0 or not vim.api.nvim_buf_is_loaded(b) then return end
 for _,client in ipairs(S.buffer_clients(b)) do
  vim.lsp.buf_detach_client(b,client.id)
  if vim.tbl_count(client.attached_buffers)==0 then client:stop(true) end
 end
 _G.veloql_start(b)
end
return M
