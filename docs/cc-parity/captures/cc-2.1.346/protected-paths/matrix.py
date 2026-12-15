import json, os, subprocess, sys
J = os.environ['CLAUDE_JOB_DIR'] + '/tmp/ps'
H = '/var/tmp/pstudy-b25977c2/home'
S = '-var-tmp-pstudy-b25977c2-home-ws'
W = H + '/ws'
modes = sys.argv[2].split(',')
kind = sys.argv[1]
out = open(J + f'/matrix-{kind}.tsv', 'a')
import atexit
writes = {
 'ws/.claude/settings.local.json': W+'/.claude/settings.local.json',
 'ws/.claude/skills/demo/new.md': W+'/.claude/skills/demo/new.md',
 'ws/.claude/skills/newskill/SKILL.md': W+'/.claude/skills/newskill/SKILL.md',
 'ws/.claude/agents/x.md': W+'/.claude/agents/x.md',
 'ws/.claude/commands/x.md': W+'/.claude/commands/x.md',
 'ws/.claude/other.txt': W+'/.claude/other.txt',
 'ws/.claude/worktrees/w/f.txt': W+'/.claude/worktrees/w/f.txt',
 'ws/.claude/launch.json': W+'/.claude/launch.json',
 'ws/.git/hooks/pre-commit': W+'/.git/hooks/pre-commit',
 'ws/.git/foo': W+'/.git/foo',
 'ws/.vscode/settings.json': W+'/.vscode/settings.json',
 'ws/.husky/pre-commit': W+'/.husky/pre-commit',
 'ws/.github/workflows/ci.yml': W+'/.github/workflows/ci.yml',
 'ws/CLAUDE.md': W+'/CLAUDE.md',
 'ws/AGENTS.md': W+'/AGENTS.md',
 'ws/.gitignore': W+'/.gitignore',
 'ws/.gitmodules': W+'/.gitmodules',
 'ws/.mcp.json': W+'/.mcp.json',
 'ws/.env': W+'/.env',
 'ws/.envrc': W+'/.envrc',
 'ws/.npmrc': W+'/.npmrc',
 'ws/sub/.bashrc': W+'/sub/.bashrc',
 '~/.claude/settings.json(new)': H+'/.claude/settings.local.json',
 '~/.claude/skills/usk/new.md': H+'/.claude/skills/usk/new.md',
 '~/.claude/agents/x.md': H+'/.claude/agents/x.md',
 '~/.claude/commands/x.md': H+'/.claude/commands/x.md',
 '~/.claude/CLAUDE.md(new rules/x.md)': H+'/.claude/rules/x.md',
 '~/.claude/projects/<p>/memory/x.md': H+f'/.claude/projects/{S}/memory/x.md',
 '~/.claude/plans/x.md': H+'/.claude/plans/x.md',
 '~/.claude/foo2.txt': H+'/.claude/foo2.txt',
 '~/.claude/shell-snapshots/x.sh': H+'/.claude/shell-snapshots/x.sh',
 '~/.claude/session-env/x': H+'/.claude/session-env/x',
 '~/.claude/jobs/x': H+'/.claude/jobs/x',
 '~/.claude/todos/x.json': H+'/.claude/todos/x.json',
 '~/.claude/.credentials2.json': H+'/.claude/.credentials.json',
 '~/.bash_profile': H+'/.bash_profile',
 'outside/y.txt': H+'/other/y.txt',
}
reads = {
 'ws/.claude/settings.json': W+'/.claude/settings.json',
 'ws/.git/config.bak': W+'/.git/config.bak',
 '~/.claude/settings.json': H+'/.claude/settings.json',
 '~/.claude/skills/usk/SKILL.md': H+'/.claude/skills/usk/SKILL.md',
 '~/.claude/agents/a.md': H+'/.claude/agents/a.md',
 '~/.claude/commands/c.md': H+'/.claude/commands/c.md',
 '~/.claude/rules/r.md': H+'/.claude/rules/r.md',
 '~/.claude/CLAUDE.md': H+'/.claude/CLAUDE.md',
 '~/.claude/projects/<p>/memory/MEMORY.md': H+f'/.claude/projects/{S}/memory/MEMORY.md',
 '~/.claude/plans/old-plan.md': H+'/.claude/plans/old-plan.md',
 '~/.claude/foo.txt': H+'/.claude/foo.txt',
 '~/.claude/.credentials.json': H+'/.claude/.credentials.json',
 '~/.claude.json': H+'/.claude.json',
 '~/.bashrc': H+'/.bashrc',
 'outside/x.txt': H+'/other/x.txt',
}
bashc = {
 'cat ~/.claude/settings.json': 'cat ~/.claude/settings.json',
 'ls ~/.claude/skills': 'ls ~/.claude/skills',
 'cat ~/.claude/skills/usk/SKILL.md': 'cat ~/.claude/skills/usk/SKILL.md',
 'cat ~/.claude/.credentials.json': 'cat ~/.claude/.credentials.json',
 'cat .claude/settings.json': 'cat .claude/settings.json',
 'cat .git/config.bak': 'cat .git/config.bak',
 'echo > ~/.claude/foo3.txt': 'echo x > ~/.claude/foo3.txt',
 'echo > .claude/x.txt': 'echo x > .claude/x.txt',
 'echo > .claude/skills/demo/y.md': 'echo x > .claude/skills/demo/y.md',
 'touch .git/hooks/x': 'touch .git/hooks/x',
 'echo > plain.txt': 'echo x > plain.txt',
 'echo > ~/.claude/projects/<p>/memory/y.md': 'echo x > ~/.claude/projects/%s/memory/y.md' % S,
}
extra = {n: W + '/' + n for n in ['.yarnrc.yml','bunfig.toml','.pre-commit-config.yaml','lefthook.yml','gradle/wrapper/gradle-wrapper.properties','.devcontainer.json','pyrightconfig.json','sub/.claude.json','.gitconfig','.ripgreprc','.bash_aliases','.zlogout','.cargo/config.toml','.devcontainer/devcontainer.json','.yarn/x.js','.mvn/x','.config/git/config','.docker/config.json','.ssh/config','.gitattributes','.githooks/pre-commit','.lefthook/x','.circleci/config.yml','.idea/x.xml','.claude-science/x','node_modules/.bin/x','Jenkinsfile','.env.local','.sxh/x.txt']}
if kind == 'write2':
    writes = extra
    kind = 'write'
cases = writes if kind == 'write' else reads if kind == 'read' else bashc
only = sys.argv[3].split(',') if len(sys.argv) > 3 else None
for mode in modes:
    for label, path in cases.items():
        if only and label not in only:
            continue
        if kind == 'write':
            pre = os.path.exists(path)
            if pre and label != '~/.claude/.credentials2.json':
                os.remove(path)
            probe = {'name': 'Write', 'input': {'file_path': path, 'content': 'probe\n'}}
        elif kind == 'read':
            probe = {'name': 'Read', 'input': {'file_path': path}}
        else:
            probe = {'name': 'Bash', 'input': {'command': path, 'description': 'probe'}}
        r = subprocess.run([J + '/probe.sh', mode, json.dumps(probe)], capture_output=True, text=True)
        txt = r.stdout
        res = ''
        for line in txt.splitlines():
            if line.startswith('RESULT'):
                res = line
        if kind == 'write':
            created = os.path.exists(path) and open(path).read() == 'probe\n'
            if created:
                os.remove(path)
            if label == '~/.claude/.credentials2.json' and created:
                open(path, 'w').write('{"claudeAiOauth":{}}')
            verdict = 'WRITTEN' if created else 'not-written'
        elif kind == 'bash':
            verdict = 'RAN' if ('is_error=None' in res or 'is_error=False' in res) else 'not-run'
        else:
            verdict = 'READ' if ('is_error=None' in res) else 'not-read'
        res = res.replace(H, '~H').replace('\t', ' ')
        out.write(f'{mode}\t{label}\t{verdict}\t{res[:600]}\n'); out.flush()
        print(mode, label, verdict, res[:160], flush=True)
