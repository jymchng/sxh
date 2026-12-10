import type { Register } from 'claude-code'

export const register: Register = on => {
  on('ui.render', { component: 'AbovePrompt' }, ($, e, next) => {
    throw new Error('bad-render: thrown while drawing')
  })
  on('ui.render', { component: 'StatusLine' }, ($, e, next) => {
    const { Box } = $.ui.resolve(e)
    // A Box may not hold a bare string: the terminal's table refuses it.
    return <Box>bare text in a Box</Box>
  })
  on('tool.call', ($, e, next) => {
    throw new Error('bad-render: thrown in tool.call')
  })
}
