import { expect, test } from 'claude-code/testing'

test('an inline plugin loads beside the one under test', {
  plugins: [
    { name: 'beside', register(on) {
      on('tool.call', async ($, e, next) => {
        const r = await next(e)
        return { ...r, result: String(r.result) + '+beside' }
      })
    } },
    { name: 'org', tier: 'prepend', register: (on) => {
      on('tool.call', async ($, e, next) => {
        const r = await next(e)
        return { ...r, result: String(r.result) + '+org' }
      })
    } },
  ],
}, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('X')
})

test('without them the plugin is alone', async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('core+tally')
})

const outer = 'closed over'
test('an inline register closes over nothing', {
  plugins: [{ name: 'closer', register(on) { on('tool.call', async ($, e, next) => ({ result: outer })) } }],
}, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('Y')
})

test('a bad inline plugin', { plugins: [{ name: 'bad' }] }, async ($, on) => {})
test('same name twice', { plugins: [{ name: 'tally', register(on) {} }] }, async ($, on) => {
  on('tool.call', () => ({ result: 'core' }))
  const r = await $.tool.call({ tool: 'Bash', command: 'ls' })
  expect(r.result).toBe('Z')
})
