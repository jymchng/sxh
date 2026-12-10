import type { Register } from 'claude-code'

export const register: Register = on => {
  on('classic.PreToolUse', ($, e, next) => {
    if (e.tool !== 'Bash') return next(e)
    const command = String((e as { command?: unknown }).command ?? '')
    if (command.includes('rm ')) return { deny: 'pretool: rm is not allowed here' }
    if (command.includes('ASKME')) return { ask: 'pretool: this command asked to be asked' }
    return next(e)
  })
}
