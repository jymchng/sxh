#!/bin/bash
in=$(cat); echo "plugin-hook: $in" >> "$HOOKLOG"
