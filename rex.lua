-- Written by `factory rex`, which replaces this file. Keys belong in init.lua.

local terminal = "com.superlogical.terminal"

local function check(result, err)
  if result == nil then error(err or "Rex did not answer", 0) end
  return result
end

-- It runs where the focused pane is, which can be another computer.
local function pane(ctx, label, command)
  local now = rex.block.call(terminal, "process", { block_id = ctx.block_id })
  local program = now and (now.foreground or now.child)
  return rex.layout.block{
    flavor = terminal .. ".shell",
    label = label,
    options = { command = command, interactive = true, cwd = program and program.cwd },
  }
end

local function screen(ctx) return pane(ctx, "Factory", { "factory", "ui" }) end

rex.action{
  name = "factory",
  title = "Factory: Open in a Tab",
  category = "Factory",
  keywords = "plan design tasks pull request inventory",
  run = function(ctx)
    check(rex.session.new_window{ layout = screen(ctx), window_label = "Factory" })
  end,
}

rex.action{
  name = "factory_split",
  title = "Factory: Open Beside This Pane",
  category = "Factory",
  run = function(ctx)
    check(rex.session.new_split{
      anchor_id = ctx.block_id, direction = "horizontal", side = "after", focus = true, layout = screen(ctx),
    })
  end,
}

rex.action{
  name = "factory_start",
  title = "Factory: Start Work…",
  description = "Give an issue, a plan or a request to an agent in a tab of its own.",
  category = "Factory",
  args = { work = "string?" },
  run = function(ctx, args)
    local work = args.work or rex.ui.input{
      title = "Start work", placeholder = "KD-12, the file of a plan, or what you want", confirm = "Start",
    }
    if work == nil or work == "" then return end
    -- It closes by itself, unless there is an error to read.
    local run = [[factory start "$1" || { printf '\npress enter to close '; read -r _; }]]
    check(rex.session.new_layer{
      bounds = { 0.2, 0.3, 0.6, 0.3 }, focus = true,
      layout = pane(ctx, "Factory start", { "sh", "-c", run, "sh", work }),
    })
  end,
}
