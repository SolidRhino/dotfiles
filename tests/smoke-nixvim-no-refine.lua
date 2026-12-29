-- Only the local smoke process simulates a clean runner without Refine.
-- Keep all unrelated executable checks and subprocess behavior unchanged.
local executable = vim.fn.executable
vim.fn.executable = function(path)
  if type(path) == "string" and path:match("/Refine%.app/Contents/MacOS/Refine$") then
    return 0
  end
  return executable(path)
end

local system = vim.system
vim.system = function(cmd, opts, on_exit)
  if cmd[1] == "/usr/bin/mdfind" and cmd[2] == "kMDItemCFBundleIdentifier == 'com.runjuu.refine'" then
    return { wait = function() return { code = 0, stdout = "", stderr = "" } end }
  end
  return system(cmd, opts, on_exit)
end
