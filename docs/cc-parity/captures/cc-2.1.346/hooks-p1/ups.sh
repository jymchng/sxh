#!/bin/bash
# UserPromptSubmit hook: behaviour chosen by a word in the prompt
in=$(cat); [ -e /tmp/p1hk/slowflag ] && sleep 10
case "$in" in
 *BLOCK-EXIT2*) echo "EXIT2-STDERR-REASON" >&2; exit 2;;
 *BLOCK-JSON-SUPPRESS*) echo '{"decision":"block","reason":"JSON-BLOCK-REASON","hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}';;
 *BLOCK-JSON-TOPSUP*) echo '{"decision":"block","reason":"JSON-BLOCK-REASON","suppressOriginalPrompt":true}';;
 *BLOCK-JSON-NOREASON*) echo '{"decision":"block"}';;
 *BLOCK-JSON*) echo '{"decision":"block","reason":"JSON-BLOCK-REASON"}';;
 *CONTINUE-FALSE*) echo '{"continue":false,"stopReason":"STOP-REASON-TEXT"}';;
 *SLOW*) sleep 8;;
esac
exit 0
