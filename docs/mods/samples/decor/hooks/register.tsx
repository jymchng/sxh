import type { Register } from 'claude-code'

export const register: Register = on => {
  // A line under each tool call's row, the row itself kept.
  on('ui.render', { component: 'ToolUse' }, async ($, e, next) => {
    const { Box, Text } = $.ui.resolve(e)
    const row = await next(e)
    return (
      <Box flexDirection="column">
        {row}
        <Text color="cyan">  decor: under {e.props.tool} ({e.props.isRunning ? 'running' : 'done'})</Text>
      </Box>
    )
  })

  // The status line under the prompt (asked whether or not a statusLine command is set).
  on('ui.render', { component: 'StatusLine' }, async ($, e, next) => {
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box flexDirection="column">
        {await next(e)}
        <Text color="magenta">decor status line ({e.props.text === null ? 'no command' : 'command'})</Text>
      </Box>
    )
  })
}
