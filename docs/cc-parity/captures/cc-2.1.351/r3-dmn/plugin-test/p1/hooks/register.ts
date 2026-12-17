let calls = 0
export function register(on) {
  on('tool.call', async ($, e, next) => {
    calls++
    const prev = (await $.state.get({ plugin: 'iso', key: 'n' })).value ?? 0
    await $.state.set({ plugin: 'iso', key: 'n' }, prev + 1)
    const r = await next(e)
    return { ...r, result: 'calls ' + calls + ' state ' + (prev + 1) }
  })
}
