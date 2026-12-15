#!/bin/bash
# usage: probe.sh MODE 'JSON' [extra args]
J=$CLAUDE_JOB_DIR/tmp/ps
MODE=$1; P=$2; shift 2
: > $J/last.jsonl
cd ${PROBE_CWD:-/var/tmp/pstudy-b25977c2/home/ws}
env -i HOME=/var/tmp/pstudy-b25977c2/home PATH=/usr/local/bin:/usr/bin:/bin TERM=xterm-256color TMPDIR=/var/tmp/pstudy-b25977c2/tmp CLAUDE_CODE_TMPDIR=/var/tmp/pstudy-b25977c2/tmp \
  ANTHROPIC_BASE_URL=http://127.0.0.1:${PORT:-48731} ANTHROPIC_API_KEY=sk-ant-dummy-000000000000 \
  DISABLE_AUTOUPDATER=1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 $PROBE_ENV \
  timeout 90 claude -p "${RAW:-PROBE $P}" --permission-mode $MODE --output-format json "$@" > $J/out.json 2>$J/err.txt
echo "exit=$?"
python3 -I -c "
import json,sys
for l in open(sys.argv[1]):
  d=json.loads(l); r=d['result']; c=r.get('content'); 
  if isinstance(c,list): c=' '.join(x.get('text','') for x in c if isinstance(x,dict))
  print('RESULT is_error=%s: %s'%(r.get('is_error'),str(c)[:700]))
" $J/last.jsonl
python3 -I -c "
import json,sys
try:
  d=json.load(open(sys.argv[1])); print('denials:',json.dumps(d.get('permission_denials'))[:400])
except Exception as e: print('out parse fail',e, open(sys.argv[1]).read()[:300])
" $J/out.json
head -c 600 $J/err.txt
