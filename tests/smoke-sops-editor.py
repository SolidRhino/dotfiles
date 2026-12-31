#!/usr/bin/env python3
"""Exercise SOPS editor argv with the actual wrapped Neovim and synthetic state."""
import os
from pathlib import Path
import shlex
import subprocess
import tempfile

marker = b"SYNTHETIC_OLD_VALUE_b712e5b3"
assert os.environ["EDITOR"] == os.environ["VISUAL"] == "nvim"
# SOPS splits the environment value with shell-like quoting, executes argv
# directly, and appends the decrypted temporary filename as a single argument.
editor = shlex.split(os.environ.get("SOPS_EDITOR", ""))
assert editor, "SOPS_EDITOR must be explicitly configured"
assert Path(editor[0]).is_absolute(), "SOPS_EDITOR must pin an absolute editor executable"
with tempfile.TemporaryDirectory() as dirname:
    root = Path(dirname)
    env = {
        "PATH": os.environ["PATH"],
        "TERM": "xterm-256color",
        "HOME": str(root / "home"),
        "XDG_CONFIG_HOME": str(root / "config"),
        "XDG_DATA_HOME": str(root / "data"),
        "XDG_STATE_HOME": str(root / "state"),
        "XDG_CACHE_HOME": str(root / "cache"),
        "XDG_RUNTIME_DIR": str(root / "run"),
        "NVIM_LOG_FILE": str(root / "nvim.log"),
    }
    (Path(env["HOME"]) / "Documents").mkdir(parents=True)
    Path(env["XDG_RUNTIME_DIR"]).mkdir(mode=0o700)
    target = root / "arbitrary decrypted file.yaml"
    target.write_bytes(marker + b"\n")
    code = '''local old=vim.api.nvim_get_current_line();
      vim.cmd([[normal! "ayy]]); vim.fn.histadd('search',old); vim.fn.histadd('cmd',old);
      vim.api.nvim_set_current_line('replacement'); vim.cmd('write');
      vim.cmd('undo'); assert(vim.api.nvim_get_current_line()==old,'In-memory undo unavailable'); vim.cmd('redo')'''
    verify = '''assert(not vim.o.loadplugins and vim.o.shadafile=='NONE' and vim.o.history==0,'Private history/plugins not disabled');
      assert(not vim.bo.undofile and not vim.bo.swapfile and not vim.o.backup and not vim.o.writebackup,'Private file persistence enabled');
      assert(vim.o.clipboard=='' and not vim.o.modeline and not vim.o.exrc,'Private startup options missing');
      assert(#vim.opt.packpath:get()==0 and #vim.opt.runtimepath:get()==1,'Third-party plugin paths present');
      assert(package.loaded['auto-session']==nil and vim.fn.exists(':AutoSession')==0,'Session plugin loaded')'''
    def run(lua):
        wrapper = f"lua local ok,err=xpcall(function() {lua} end,debug.traceback); if not ok then io.stderr:write(err..'\\n'); vim.cmd('cquit 1') end"
        subprocess.run([*editor, "--headless", "-c", wrapper, "-c", "qa!", str(target)], env=env, cwd=root, check=True, timeout=30)
    run(code)
    assert target.read_bytes() == b"replacement\n"
    assert not any(marker in p.read_bytes() for p in root.rglob("*") if p.is_file()), "Editor persisted synthetic old value"
    run(verify)
print("SOPS editor private process and in-memory undo OK")
