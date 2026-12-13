import type { Register } from 'claude-code'

export const register: Register = on => {
  on('ui.render', { component: 'BesidePrompt' }, ($, e, next) => {
    const { Box, Text } = $.ui.resolve(e)
    return (
      <Box>
        <Text dimColor>[fp]</Text>
        <Box position="absolute" anchor="above" bottom={0} right={0} width={34} height={5} borderStyle="round">
          <Text>FLOAT rows={String(e.props.floatRows)} cols={String(e.props.floatColumns)}</Text>
        </Box>
      </Box>
    )
  })
}
