import type { Register } from 'claude-code'

// An unasked pane: it seats from 144 columns (110 for an id the person
// opened before).
export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    const out = await next(e)
    void $.ui.open({ id: 'probe-pane', title: 'Probe' })
    return out
  })

  on('ui.render', { component: 'Pane', requestId: 'probe-pane' }, async ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text>Pane body from the mod.</Text>
  })
}
