export function register(on) {
  on('command.run', { command: 'tally' }, async ($, e, next) => {
    return { text: 'tally' }
  })
  on('tool.call', async ($, e, next) => {
    const r = await next(e)
    return { ...r, result: String(r.result) + '+tally' }
  })
}
