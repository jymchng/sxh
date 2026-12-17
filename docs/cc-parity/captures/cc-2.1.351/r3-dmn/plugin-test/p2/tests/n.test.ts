import { expect, test } from 'claude-code/testing'
test('unhooked tool.call', async ($, on) => {
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r).toEqual({})
})
test('hooked prompt.submit without stub', async ($, on) => {
  const r = await $.prompt.submit({ text: 'hi' })
  expect(r).toEqual({})
})
test('session.start without stub', async ($, on) => {
  const r = await $.session.start({ cwd: '/', surface: 'terminal', isInteractive: true })
  expect(r).toEqual({})
})
