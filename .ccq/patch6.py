p='tests/tui/composer_keys_test.go'
s=open(p).read()
old='''	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	waitIdle(term)
	term.Send(harness.KeyEnter)
	term.WaitFlat("(fake) queued-alpha")
	waitIdle(term)'''
assert old in s
s=s.replace(old,'''	// (With text in the composer the idle footer hint is not shown, so
	// the end of the turn is the interrupt hint going away.)
	f.d.Release("stream")
	term.WaitFlat(streamCompleteMark)
	term.WaitGone(hintInterrupt)
	term.Send(harness.KeyEnter)
	term.WaitFlat("(fake) queued-alpha")
	waitIdle(term)''')
old='''	term.WaitFlat("(fake) queued-beta")
	waitIdle(term)
	term.Send(harness.KeyEnter)'''
assert old in s
s=s.replace(old,'''	term.WaitFlat("(fake) queued-beta")
	term.WaitGone(hintInterrupt)
	term.Send(harness.KeyEnter)''')
open(p,'w').write(s)
