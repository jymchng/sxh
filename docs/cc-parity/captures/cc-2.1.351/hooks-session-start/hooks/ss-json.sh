#!/bin/bash
# SessionStart hook: logs its stdin, prints JSON with a systemMessage
in=$(cat); echo "ss-json: $in" >> "$HOOKLOG"
src=$(printf '%s' "$in" | sed -n 's/.*"source":"\([a-z]*\)".*/\1/p')
printf '{"systemMessage":"SGN-SYSMSG source=%s"}\n' "$src"
