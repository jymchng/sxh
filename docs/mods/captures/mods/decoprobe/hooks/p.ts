import type { Register } from 'claude-code'

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'deco', description: 'fill with decorations' })
    await $.command.register({ name: 'paint', description: 'fill then paint' })
    await $.command.register({ name: 'vt', description: 'caret at a virtual text' })
    await $.command.register({ name: 'nl', description: 'newline in a virtual text' })
    await $.command.register({ name: 'wrap', description: 'virtual text at the wrap' })
    return next(e)
  })
  on('command.run', { command: 'deco' }, async $ => {
    const r = await $.prompt.fill({
      text: 'hello big world end',
      cursor: 3,
      decorations: [
        { start: 0, end: 5, color: 'warning', bold: true },
        { start: 6, end: 9, underline: true, italic: true },
        { start: 10, end: 15, backgroundColor: 'blue', strikethrough: true },
        { start: 6, end: 6, virtualText: ' VT', dimColor: true },
        { start: 16, end: 19, color: '#ff00ff' },
      ],
    })
    return { text: 'deco ' + JSON.stringify(r) }
  })
  on('command.run', { command: 'vt' }, async $ => {
    const r = await $.prompt.fill({ text: 'ab cd', cursor: 3, decorations: [{ start: 3, end: 3, virtualText: 'XY', color: 'error' }, { start: 5, end: 5, virtualText: '<end>', dimColor: true }, { start: 0, end: 1, virtualText: '\tT\u0007', bold: true }] })
    return { text: 'vt ' + JSON.stringify(r) }
  })
  on('command.run', { command: 'nl' }, async $ => {
    await $.prompt.fill({ text: 'aaaa bbbb', decorations: [{ start: 5, end: 5, virtualText: 'L1\nL2', color: 'error' }] })
    return { text: 'nl' }
  })
  on('command.run', { command: 'wrap' }, async $ => {
    await $.prompt.fill({ text: 'x'.repeat(40) + ' ' + 'w'.repeat(40) + ' yyyy zzzz', cursor: 0, decorations: [{ start: 10, end: 10, virtualText: 'V'.repeat(12), color: 'error' }] })
    return { text: 'wrap' }
  })
  on('command.run', { command: 'paint' }, async $ => {
    await $.prompt.read()
    await $.prompt.fill({ text: 'abc def ghi' })
    await new Promise(r => setTimeout(r, 300))
    const box = await $.prompt.read()
    const r = await $.prompt.paint({ text: box.text, decorations: [{ start: 0, end: 3, color: 'error' }, { start: 4, end: 7, dimColor: true }, { start: 8, end: 8, virtualText: '<v>', color: 'success' }] })
    return { text: 'paint ' + JSON.stringify(box) + JSON.stringify(r) }
  })
}
