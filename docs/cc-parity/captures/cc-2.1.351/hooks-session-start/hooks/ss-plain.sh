#!/bin/bash
# SessionStart hook: logs its stdin, prints plain text
in=$(cat); echo "ss-plain: $in" >> "$HOOKLOG"
echo "SGN-PLAIN stdout line"
