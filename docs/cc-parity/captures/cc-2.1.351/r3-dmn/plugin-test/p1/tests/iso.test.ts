import { expect, test } from 'claude-code/testing'
let top = 0
const seen: string[] = []
test('first', async ($, on) => {
  top++
  on('tool.call', () => ({ result: 'ok' }))
  const r1 = await $.tool.call({ tool: 'Bash', command: 'ls' })
  const r2 = await $.tool.call({ tool: 'Bash', command: 'ls' })
  seen.push(r1.result, r2.result)
  expect(r2.result).toBe('calls 2 state 2')
})
test('second sees fresh plugin and shared top', async ($, on) => {
  top++
  on('tool.call', () => ({ result: 'ok' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('calls 1 state 1')
  expect(top).toBe(2)
  expect(seen.length).toBe(2)
})
test('third: stubs of earlier tests are gone', async ($, on) => {
  await expect($.tool.call({ tool: 'Bash', command: 'ls' })).resolves.toBeDefined()
})
