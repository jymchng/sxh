package shellenv

// findShadow shadows find in the snapshot (bash and zsh), as Claude
// Code 2.1.353's snapshot does (D353-15): `find … -prune … -delete`
// deletes what -prune was meant to keep, because -delete turns on
// -depth, which visits a folder's contents before the folder and so
// makes -prune do nothing. The shadow refuses the command with Claude
// Code's text and status 2; any other find runs as written.
const findShadow = `# Shadow find to refuse -prune with -delete
unalias find 2>/dev/null || true
function find {
  if [[ " ${1+$*} " == *' -prune '* && " ${1+$*} " == *' -delete '* ]]; then
    echo "find: -prune does nothing with -delete, because -delete visits each folder's contents first. Nothing was deleted. Use -exec rm {} + in place of -delete." >&2; return 2
  fi
  command find ${1+"$@"}
}
`
