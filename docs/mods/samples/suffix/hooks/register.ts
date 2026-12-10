import type { Register } from 'claude-code'

export const register: Register = on => {
  on('prompt.submit', ($, e, next) =>
    e.text.startsWith('SUFFIX') ? next({ ...e, text: `${e.text} [suffixed by mod]` }) : next(e),
  )
}
