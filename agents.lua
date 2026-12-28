-- Prints the panes that factory start opened, with what their programs
-- report. Only with calls that Rex 1.0 has.
local terminal = "com.superlogical.terminal"
local out = {}
for _, s in ipairs(assert(rex.call("session.list", {})).sessions or {}) do
  rex.call("session.attach", { session_id = s.session_id })
  local list = rex.call("session.list_blocks", { session_id = s.session_id })
  for _, b in ipairs(list and list.blocks or {}) do
    if b.flavor == terminal .. ".shell" and b.label:find(" ", 1, true) then
      local at = { session_id = s.session_id, block_id = b.block_id }
      local now = rex.block.call(terminal, "process", at)
      local status = rex.block.call(terminal, "program_status", at)
      print(rex.json.encode{
        block = b.block_id, label = b.label, ended = now ~= nil and now.child == nil,
        records = status and status.records and #status.records > 0 and status.records or nil,
      })
    end
  end
end
