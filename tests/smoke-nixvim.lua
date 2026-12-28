-- Do not reset v:errmsg or suppress a startup failure. Report the individual
-- assertions so a rolling input update identifies the exact incompatibility.
local startup_error = vim.v.errmsg
local obsidian = vim.fn.exists(":Obsidian")
local refine = vim.fn.exists(":RefineCheck")

io.stderr:write(string.format(
  "Nixvim smoke: v:errmsg=%q, :Obsidian=%d (expected 2), :RefineCheck=%d (expected 0)\n",
  startup_error, obsidian, refine
))

if startup_error ~= "" or obsidian ~= 2 or refine ~= 0 then
  local ok, messages = pcall(vim.fn.execute, "messages")
  if ok and messages ~= "" then
    io.stderr:write("Neovim :messages:\n" .. messages .. "\n")
  end
  vim.cmd("cquit 1")
  return
end

-- Exercise the default file explorer too: Neovim 0.13 introduced dir.lua,
-- and MiniFiles must own directory edits without a swallowed startup error.
local ok, failure = xpcall(function()
  local directory = vim.fn.tempname()
  vim.fn.mkdir(directory, "p")
  vim.cmd.edit(vim.fn.fnameescape(directory))
  assert(vim.wait(1000, function()
    return MiniFiles.get_explorer_state() ~= nil
  end, 10), "MiniFiles did not open a directory")
  MiniFiles.close()
  vim.fn.delete(directory, "d")
  assert(vim.v.errmsg == "", "Directory browsing error: " .. vim.v.errmsg)
end, debug.traceback)
if not ok then
  io.stderr:write(failure .. "\n")
  vim.cmd("cquit 1")
end
