import type { Register } from 'claude-code'

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    $.ui.toast('hello: loaded')
    $.ui.status('hello status')
    console.log('hello: console.log at session.start')
    return next(e)
  })
}
