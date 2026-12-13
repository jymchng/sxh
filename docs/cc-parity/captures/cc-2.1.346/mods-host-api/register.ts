import type { Register } from 'claude-code'

export const register: Register = on => {
  on('prompt.submit', async ($, e, next) => {
    console.log('ATT ' + JSON.stringify(e.attachments ?? null))
    const id = e.attachments?.[0]?.id
    const a = await $.prompt.media({ id: id ?? 'nope' })
    console.log('MEDIA1 ' + JSON.stringify({ ...a, base64: a.base64 ? a.base64.length : undefined }))
    const b = await $.prompt.media({ id: 'missing-id' })
    console.log('MEDIA2 ' + JSON.stringify(b))
    const c = await $.prompt.media({ id: id ?? 'nope', offset: 999999 })
    console.log('MEDIA3 ' + JSON.stringify(c))
    const s = await $.prompt.suggest({ text: 'try this next' })
    console.log('SUGGEST ' + JSON.stringify(s))
    try { await $.telemetry.mark({ feature: 'learn_page', kind: 'ok' }); console.log('MARK ok') } catch (err) { console.log('MARK ' + String(err)) }
    try { await $.telemetry.log({ to: 'collector', event: 'scan_done', attributes: { findings: 2 } }); console.log('LOGC ok') } catch (err) { console.log('LOGC ' + String(err)) }
    try { await $.telemetry.log({ event: 'survey_answered', props: { answer: 2 } }); console.log('LOGA ok') } catch (err) { console.log('LOGA ' + String(err)) }
    try { await $.telemetry.log({ to: 'collector', event: 'Bad Name' }); console.log('LOGB ok') } catch (err) { console.log('LOGB ' + String(err)) }
    try { await ($.telemetry.mark as any)({ feature: 'x' }); console.log('MARKB ok') } catch (err) { console.log('MARKB ' + String(err)) }
    try { await ($.telemetry.log as any)('x'); console.log('LOGS ok') } catch (err) { console.log('LOGS ' + String(err)) }
    return next(e)
  })
  on('session.end', async ($, e, next) => {
    const m = await $.prompt.media({ id: 'image-1' })
    console.log('MEDIA4 ' + JSON.stringify(m))
    return next(e)
  })
}
