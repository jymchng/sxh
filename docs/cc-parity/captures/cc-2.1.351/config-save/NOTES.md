# Saving `.claude.json` in a read-only folder (D348-54)

Claude Code 2.1.351, Linux, 2026-12-17, offline: scratch HOME, a
`CLAUDE_CONFIG_DIR` holding a writable `.claude.json`, then
`claude mcp add -s user <name> -- echo hi` under
`strace -f -e trace=openat,rename,mkdir,unlink,flock,write,ftruncate`.

Writable folder (the normal save):

    mkdir("<config>/.claude.json.lock", 0777) = 0
    openat(…, "<config>/.claude.json.tmp.<pid>.<hex>", O_WRONLY|O_CREAT|O_EXCL, 0600) = 7
    rename("<config>/.claude.json.tmp.<pid>.<hex>", "<config>/.claude.json") = 0

Folder `chmod 555`, file writable:

    mkdir("<config>/.claude.json.lock", 0777) = -1 EACCES (Permission denied)
    openat(…, "<config>/.claude.json.tmp.<pid>.<hex>", O_WRONLY|O_CREAT|O_EXCL, 0600) = -1 EACCES
    openat(…, "<config>/.claude.json", O_RDWR|O_CREAT, 0666) = 7
    write(7, "{\n  \"firstStartTime\": …", 733) = 733

The command printed "Added stdio MCP server zz …" and the file held the
server: the lock is skipped and the file is rewritten in place.

sxh: internal/sxhhome/global.go UpdateGlobal (a lock that fails with
EACCES/EPERM/EROFS is skipped) and writeGlobalFile (in-place rewrite when
the temporary file cannot be created); test TestUpdateGlobalReadOnlyFolder.
sxh's lock is a flock'd file (`.sxh.json.lock`), not a folder.
