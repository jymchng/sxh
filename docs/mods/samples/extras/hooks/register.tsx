import type { Register } from 'claude-code'

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'props', description: 'Open a pane that prints its props' })
    return next(e)
  })
  on('command.run', { command: 'props' }, async $ => {
    const r = await $.ui.open({ id: 'props', title: 'Props' })
    return { text: `open: ${JSON.stringify(r)}` }
  })
  on('ui.render', { component: 'Pane', requestId: 'props' }, async ($, e) => {
    const { Box, Text } = $.ui.resolve(e)
    const p = e.props
    return (
      <Box flexDirection="column">
        <Text bold>title={p.title}</Text>
        <Text>placement={p.placement} bodyColumns={p.bodyColumns}</Text>
        <Text>isFocused={String(p.isFocused)}</Text>
        <Text>viewport={JSON.stringify(e.viewport)}</Text>
        <Text>scroll={JSON.stringify(p.scroll)}</Text>
      </Box>
    )
  })
  on('ui.render', { component: 'AbovePrompt' }, async ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text color="green">extras band: maxRows={e.props.maxRows} bodyColumns={e.props.bodyColumns} isWorking={String(e.props.isWorking)}</Text>
  })
  on('ui.render', { component: 'BesidePrompt' }, async ($, e) => {
    const { Text } = $.ui.resolve(e)
    return <Text color="yellow">[beside {e.props.maxColumns}]</Text>
  })
  on('ui.render', { component: 'Welcome' }, async ($, e) => {
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box borderStyle="round" paddingX={1}>
        <Text>extras: a welcome of its own</Text>
      </Box>
    )
  })
  on('ui.render', { component: 'Underlay' }, async ($, e) => {
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box position="absolute" marginTop={e.props.rows - 3} marginLeft={e.props.columns - 12}>
        <Text dimColor>underlay {e.props.columns}x{e.props.rows}</Text>
      </Box>
    )
  })
}
