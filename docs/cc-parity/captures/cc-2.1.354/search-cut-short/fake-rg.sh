#!/bin/bash
echo "$(date +%s.%N) $*" >> "$HOME/rg.log"
case "$*" in *--version*) echo "ripgrep 14.1.0"; exit;; esac
case "$*" in *SLOWPAT*|*slow*) :;; *) exit 1;; esac
trap 'echo "TERM $(date +%s.%N)" >> $HOME/rg.log; exit 143' TERM INT
case "$*" in *NONE*) :;;
 *--files*slow*|*-l*) for i in 1 2 3; do echo "$HOME/../w/f$i.txt"; done;;
 *-c*) for i in 1 2 3; do echo "$HOME/../w/f$i.txt:$i"; done;;
 *) for i in 1 2 3; do echo "$HOME/../w/f$i.txt:$i:SLOWPAT line $i"; done;; esac
sleep ${RGSLEEP:-60} & wait $!
