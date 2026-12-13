import type { Register } from 'claude-code'

export const register: Register = on => {
  on('tool.call', { tool: 'Bash' }, ($, e, next) => {
    $.ui.toast('T ' + Array.from({ length: 60 }, (_, i) => 'word' + i).join(' '), { timeoutMs: 60000 })
    return next(e)
  })
}
