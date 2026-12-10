import { atom, read, update } from 'claude-code'
import type { Register } from 'claude-code'

const count = atom({ plugin: 'probe', key: 'count' } as const, 0)

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({
      name: 'probe',
      description: 'Run one probe of the mod runtime',
      argumentHint: '<toast|bar|status|clear|ask|throw|loop|store|state|fs|http|proc|log|notify|run>',
    })
    await $.tool.register({
      name: 'echo',
      description: 'Echoes its text back. Use when the user says RUNMODTOOL.',
      inputSchema: {
        type: 'object',
        properties: { text: { type: 'string' } },
        required: ['text'],
      },
      isDeferred: false,
    })
    return next(e)
  })

  on('tool.run', { tool: 'mcp__probe__echo' }, async ($, e) => {
    // The result of a mod tool must be a string or a content-block array:
    // an object fails "does not match its output shape" (captured live).
    return { result: `echo: ${e.text}` }
  })

  on('command.run', { command: 'probe' }, async ($, e) => {
    const arg = e.args.trim()
    switch (arg) {
      case 'toast':
        $.ui.toast('probe: a toast')
        return { text: 'toasted' }
      case 'bar':
        $.ui.toast('probe: a bar line', { place: 'bar', key: 'b1' })
        return { text: 'bar toast' }
      case 'status':
        $.ui.status('probe status line')
        return { text: 'status set' }
      case 'clear':
        $.ui.status(undefined)
        return { text: 'status cleared' }
      case 'ask': {
        const pick = await $.ui.ask('Which one?', ['Alpha', 'Beta'])
        return { text: `picked ${pick}` }
      }
      case 'throw':
        throw new Error('probe: thrown on purpose')
      case 'loop': {
        let i = 0
        while (true) i++
      }
      case 'store': {
        const got = await $.store.get('runs')
        const n = (typeof got === 'number' ? got : 0) + 1
        await $.store.set('runs', n)
        return { text: `store runs=${n} (was ${JSON.stringify(got)})` }
      }
      case 'state': {
        await update($, count, n => (n ?? 0) + 1)
        return { text: `state count=${await read($, count)}` }
      }
      case 'fs': {
        await $.fs.write('probe-out.txt', 'written by probe\n')
        const t = await $.fs.read('probe-out.txt')
        const outside = await $.fs.read('/etc/hostname').catch((x: Error) => `ERR ${x.message}`)
        return { text: `fs read back: ${JSON.stringify(t)}; /etc/hostname: ${JSON.stringify(outside)}` }
      }
      case 'http': {
        const r = await $.http.fetch('http://127.0.0.1:9/nothing').catch((x: Error) => ({ status: -1, text: x.message }))
        return { text: `http: ${r.status} ${String(r.text).slice(0, 120)}` }
      }
      case 'proc': {
        const r = await $.process.run(['echo', 'from-process'])
        return { text: `proc: ${JSON.stringify(r).slice(0, 300)}` }
      }
      case 'log':
        console.log('probe: console.log line')
        console.error('probe: console.error line')
        $.ui.log('probe: ui.log line')
        return { text: 'logged' }
      case 'notify': {
        const r = await $.ui.notify('probe notification')
        return { text: `notify: ${JSON.stringify(r)}` }
      }
      default:
        return { text: `probe: unknown "${arg}"` }
    }
  })
}
