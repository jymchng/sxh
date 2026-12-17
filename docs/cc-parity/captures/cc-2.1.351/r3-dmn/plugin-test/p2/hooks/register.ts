export function register(on) {
  on('prompt.submit', async ($, e, next) => next(e))
}
