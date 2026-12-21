export const meta = { name: 'alpha-meta', description: 'workflow alpha-meta', whenToUse: 'when alpha-meta is wanted' }
const a = await agent('wfsub one')
const c = await workflow('probe:delta')
return { a, c }
