p='tests/tui/testdata/scripts/scenarios.json'
s=open(p).read()
old='''    }
  ],
  "on_exhausted": "echo"
}'''
assert old in s
s=s.replace(old,'''    },
    {
      "name": "background",
      "match": "^e2e background",
      "steps": [
        {
          "text": ["Starting it in the background."],
          "tool_calls": [
            {"id": "call_bg", "name": "execute_shell", "args": {"command": "sleep 45", "run_in_background": true}}
          ]
        },
        {
          "text": ["Background-started-marker."]
        }
      ]
    }
  ],
  "on_exhausted": "echo"
}''')
open(p,'w').write(s)
p='tests/tui/fixtures_test.go'
s=open(p).read()
old='"unicode", "ansi", "long"} {'
assert old in s
s=s.replace(old,'"unicode", "ansi", "long", "background"} {')
open(p,'w').write(s)
p='tests/tui/main_test.go'
s=open(p).read()
old='''	// readyN numbers the readiness probes (see connected).
	readyN int
}'''
assert old in s
s=s.replace(old,'''	// readyN numbers the readiness probes (see connected).
	readyN int
	// env is added to the environment of every TUI opened ("K=V").
	env []string
}''')
old='''			Env:  tuiEnv(f.d, home),'''
assert old in s
s=s.replace(old,'''			Env:  append(tuiEnv(f.d, home), f.env...),''')
open(p,'w').write(s)
