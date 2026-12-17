import { expect, test } from 'claude-code/testing'
test('resolves on Error', async () => { await expect(Promise.reject(new TypeError('bad thing'))).resolves.toBe(1) })
test('resolves on value', async () => { await expect(Promise.reject(42)).resolves.toBe(1) })
test('rejects on value', async () => { await expect(Promise.resolve(7)).rejects.toThrow('x') })
test('not resolves', async () => { await expect(Promise.resolve(7)).resolves.not.toBe(7) })
