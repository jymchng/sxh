export const meta = { name: 'count-readme-lines', description: 'Count README lines independently and sum', phases: [{ title: 'Count' }] }
const schema = { type: 'object', properties: { lines: { type: 'number' } }, required: ['lines'], additionalProperties: false }
phase('Count')
const counts = await parallel([
  () => agent('Count the number of lines in README.md in the current repository. Return only the count.', { label: 'Count README A', phase: 'Count', schema }),
  () => agent('Independently count the number of lines in README.md in the current repository. Return only the count.', { label: 'Count README B', phase: 'Count', schema })
])
return { sum: counts.reduce((total, result) => total + (result?.lines ?? 0), 0) }