-- The chunk the host sends with every nvim_exec_lua: it names a veloql_
-- function and passes its arguments (see host.lua).
return _G.veloql_call(...)
