import type { Register } from 'claude-code'

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    await $.command.register({ name: 'deco', description: 'fill with decorations' })
    await $.command.register({ name: 'paint', description: 'fill then paint' })
    await $.command.register({ name: 'vt', description: 'caret at a virtual text' })
    await $.command.register({ name: 'nl', description: 'newline in a virtual text' })
    await $.command.register({ name: 'w1', description: 'wrap without virtual text' })
    await $.command.register({ name: 'fg', description: 'named colours' })
    await $.command.register({ name: 'n51', description: 'wrap 51' })
    for (const n of [95, 96, 97, 98]) await $.command.register({ name: 'h' + n, description: 'run of ' + n })
    await $.command.register({ name: 'sp', description: 'hanging space' })
    await $.command.register({ name: 'ud', description: 'up and down past a virtual text' })
    await $.command.register({ name: 'sug', description: 'a long suggestion' })
    for (const n of ['k1', 'k2', 'k3', 'k4']) await $.command.register({ name: n, description: 'caret over ' + n })
    await $.command.register({ name: 'n52', description: 'wrap 52' })
    await $.command.register({ name: 'bgc', description: 'named backgrounds' })
    await $.command.register({ name: 'w2', description: 'wrap with virtual text' })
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
  on('command.run', { command: 'w1' }, async $ => {
    await $.prompt.fill({ text: 'x'.repeat(92) + ' yyyy zzzz', cursor: 0 })
    return { text: 'w1' }
  })
  on('command.run', { command: 'w2' }, async $ => {
    await $.prompt.fill({ text: 'x'.repeat(84) + ' yyyy zzzz', cursor: 0, decorations: [{ start: 10, end: 10, virtualText: 'V'.repeat(8) }] })
    return { text: 'w2' }
  })
  const names = ['black','red','green','yellow','blue','magenta','cyan','white','gray','redBright','greenBright','yellowBright','blueBright','magentaBright','cyanBright','whiteBright','suggestion','claude','permission','planMode']
  const named = (key: string) => {
    let text = '', decorations: any[] = []
    for (const [i, n] of names.entries()) { const s = text.length; text += String.fromCharCode(65 + i) + 'x '; decorations.push({ start: s, end: s + 2, [key]: n }) }
    return { text, decorations, cursor: text.length }
  }
  on('command.run', { command: 'fg' }, async $ => { await $.prompt.fill(named('color')); return { text: 'fg' } })
  on('command.run', { command: 'bgc' }, async $ => { await $.prompt.fill(named('backgroundColor')); return { text: 'bg' } })
  on('command.run', { command: 'n51' }, async $ => { await $.prompt.fill({ text: 'x'.repeat(51) + ' yyyy zzzz', cursor: 0 }); return { text: 'n51' } })
  on('command.run', { command: 'n52' }, async $ => { await $.prompt.fill({ text: 'x'.repeat(52) + ' yyyy zzzz', cursor: 0 }); return { text: 'n52' } })
  for (const n of [95, 96, 97, 98]) on('command.run', { command: 'h' + n }, async $ => { await $.prompt.fill({ text: 'x'.repeat(n) }); return { text: 'h' + n } })
  on('command.run', { command: 'sp' }, async $ => { await $.prompt.fill({ text: 'x'.repeat(96) + ' z' }); return { text: 'sp' } })
  on('command.run', { command: 'ud' }, async $ => { await $.prompt.fill({ text: 'abcdefgh\n0123456789', cursor: 2, decorations: [{ start: 1, end: 1, virtualText: 'VVVV' }] }); return { text: 'ud' } })
  on('command.run', { command: 'sug' }, async $ => { const r = await $.prompt.suggest({ text: 'abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJ' }); return { text: 'sug ' + JSON.stringify(r) } })
  const kd: Record<string, any> = { k1: { color: 'black' }, k2: { color: 'blue', backgroundColor: 'blue' }, k3: { backgroundColor: 'white' }, k4: { color: 'red', backgroundColor: 'green' } }
  for (const n of ['k1', 'k2', 'k3', 'k4']) on('command.run', { command: n }, async $ => { await $.prompt.fill({ text: 'abc', cursor: 1, decorations: [{ start: 0, end: 3, ...kd[n] }] }); return { text: n } })
  on('command.run', { command: 'paint' }, async $ => {
    await $.prompt.read()
    await $.prompt.fill({ text: 'abc def ghi' })
    await new Promise(r => setTimeout(r, 300))
    const box = await $.prompt.read()
    const r = await $.prompt.paint({ text: box.text, decorations: [{ start: 0, end: 3, color: 'error' }, { start: 4, end: 7, dimColor: true }, { start: 8, end: 8, virtualText: '<v>', color: 'success' }] })
    return { text: 'paint ' + JSON.stringify(box) + JSON.stringify(r) }
  })
}
