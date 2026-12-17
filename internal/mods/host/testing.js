((kit) => {
  'use strict';
  // The claude-code/testing kit (sxh plugin test). kit is the Go side:
  // kit.on(name, matcher?, fn) registers a stub beneath the plugin,
  // kit.fire(name, e) raises an event as Claude Code and resolves to its
  // result, kit.stream(name, e) returns a pull function for a streaming one.
  const G = globalThis;
  const tests = [];
  const failures = [];
  let tierName = 'user';
  const prefix = [];

  class AssertionError extends Error {
    constructor(message) {
      super(message);
      this.name = 'AssertionError';
    }
  }

  const fmt = (v, depth = 0) => {
    if (v === undefined) return 'undefined';
    if (v === null) return 'null';
    if (typeof v === 'string') return JSON.stringify(v);
    if (typeof v === 'number' || typeof v === 'boolean' || typeof v === 'bigint') return String(v);
    if (typeof v === 'function') return `[Function${v.name ? ' ' + v.name : ''}]`;
    if (v instanceof RegExp) return String(v);
    if (v instanceof Error) return `[${v.name}: ${v.message}]`;
    if (depth > 4) return Array.isArray(v) ? '[Array]' : '[Object]';
    const pad = '  '.repeat(depth + 1), end = '  '.repeat(depth);
    if (Array.isArray(v)) {
      if (v.length === 0) return '[]';
      return '[\n' + v.map((x) => pad + fmt(x, depth + 1) + ',').join('\n') + '\n' + end + ']';
    }
    const keys = Object.keys(v);
    if (keys.length === 0) return '{}';
    return '{\n' + keys.map((k) => pad + (/^[A-Za-z_$][\w$]*$/.test(k) ? k : JSON.stringify(k)) + ': ' + fmt(v[k], depth + 1) + ',').join('\n') + '\n' + end + '}';
  };

  const equals = (a, b, strict) => {
    if (Object.is(a, b)) return true;
    if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false;
    if (a instanceof RegExp || b instanceof RegExp) return String(a) === String(b);
    if (a instanceof Date && b instanceof Date) return a.getTime() === b.getTime();
    if (Array.isArray(a) !== Array.isArray(b)) return false;
    if (strict && Object.getPrototypeOf(a) !== Object.getPrototypeOf(b)) return false;
    const ka = Object.keys(a).filter((k) => strict || a[k] !== undefined);
    const kb = Object.keys(b).filter((k) => strict || b[k] !== undefined);
    if (ka.length !== kb.length) return false;
    for (const k of ka) if (!Object.prototype.hasOwnProperty.call(b, k) || !equals(a[k], b[k], strict)) return false;
    return true;
  };

  const subset = (obj, pat) => {
    if (typeof pat !== 'object' || pat === null) return equals(obj, pat);
    if (typeof obj !== 'object' || obj === null) return false;
    if (Array.isArray(pat)) return Array.isArray(obj) && obj.length === pat.length && pat.every((p, i) => subset(obj[i], p));
    return Object.keys(pat).every((k) => subset(obj[k], pat[k]));
  };

  // The matcher's name reads as Claude Code 2.1.351 writes it:
  // `expect(received).resolves.not.toBe()`.
  const fail = (name, isNot, lines, how) => {
    const err = new AssertionError(`expect(received).${how ? how + '.' : ''}${isNot ? 'not.' : ''}${name}()\n\n${lines.join('\n')}`);
    failures.push(err);
    throw err;
  };

  const matchers = (received, isNot, how) => {
    const check = (name, pass, lines) => {
      if (pass === isNot) fail(name, isNot, lines(), how);
    };
    const exp = (e) => () => [`Expected: ${isNot ? 'not ' : ''}${fmt(e)}`, `Received: ${fmt(received)}`];
    const m = {
      toBe: (e) => check('toBe', Object.is(received, e), exp(e)),
      toEqual: (e) => check('toEqual', equals(received, e, false), exp(e)),
      toStrictEqual: (e) => check('toStrictEqual', equals(received, e, true), exp(e)),
      toMatchObject: (e) => check('toMatchObject', subset(received, e), exp(e)),
      toBeDefined: () => check('toBeDefined', received !== undefined, () => [`Received: ${fmt(received)}`]),
      toBeUndefined: () => check('toBeUndefined', received === undefined, () => [`Received: ${fmt(received)}`]),
      toBeNull: () => check('toBeNull', received === null, () => [`Received: ${fmt(received)}`]),
      toBeTruthy: () => check('toBeTruthy', !!received, () => [`Received: ${fmt(received)}`]),
      toBeFalsy: () => check('toBeFalsy', !received, () => [`Received: ${fmt(received)}`]),
      toBeNaN: () => check('toBeNaN', Number.isNaN(received), () => [`Received: ${fmt(received)}`]),
      toBeGreaterThan: (e) => check('toBeGreaterThan', received > e, () => [`Expected: > ${fmt(e)}`, `Received: ${fmt(received)}`]),
      toBeGreaterThanOrEqual: (e) => check('toBeGreaterThanOrEqual', received >= e, () => [`Expected: >= ${fmt(e)}`, `Received: ${fmt(received)}`]),
      toBeLessThan: (e) => check('toBeLessThan', received < e, () => [`Expected: < ${fmt(e)}`, `Received: ${fmt(received)}`]),
      toBeLessThanOrEqual: (e) => check('toBeLessThanOrEqual', received <= e, () => [`Expected: <= ${fmt(e)}`, `Received: ${fmt(received)}`]),
      toBeCloseTo: (e, digits = 2) => check('toBeCloseTo', Math.abs(received - e) < Math.pow(10, -digits) / 2, exp(e)),
      toBeInstanceOf: (c) => check('toBeInstanceOf', received instanceof c, () => [`Expected constructor: ${c && c.name}`, `Received: ${fmt(received)}`]),
      toBeTypeOf: (t) => check('toBeTypeOf', typeof received === t, () => [`Expected type: ${t}`, `Received type: ${typeof received}`]),
      toHaveLength: (n) => check('toHaveLength', received != null && received.length === n, () => [`Expected length: ${n}`, `Received length: ${received == null ? received : received.length}`]),
      toContain: (x) => check('toContain', received != null && (typeof received === 'string' ? received.includes(x) : Array.from(received).some((y) => Object.is(y, x))), () => [`Expected to contain: ${fmt(x)}`, `Received: ${fmt(received)}`]),
      toContainEqual: (x) => check('toContainEqual', received != null && Array.from(received).some((y) => equals(y, x)), () => [`Expected to contain: ${fmt(x)}`, `Received: ${fmt(received)}`]),
      toMatch: (p) => check('toMatch', typeof received === 'string' && (p instanceof RegExp ? p.test(received) : received.includes(p)), () => [`Expected pattern: ${fmt(p)}`, `Received: ${fmt(received)}`]),
      toHaveProperty: (path, ...v) => {
        const keys = Array.isArray(path) ? path : String(path).split('.');
        let cur = received, has = true;
        for (const k of keys) {
          if (cur == null || !(k in Object(cur))) { has = false; break; }
          cur = cur[k];
        }
        check('toHaveProperty', has && (v.length === 0 || equals(cur, v[0])), () => [`Expected path: ${fmt(path)}`, ...(v.length ? [`Expected value: ${fmt(v[0])}`] : []), `Received: ${fmt(received)}`]);
      },
      toThrow: (e) => {
        let thrown, did = false;
        if (how === 'rejects') { thrown = received; did = true; }
        else {
          try { received(); } catch (x) { thrown = x; did = true; }
        }
        const msg = thrown && thrown.message !== undefined ? thrown.message : String(thrown);
        const pass = did && (e === undefined || (e instanceof RegExp ? e.test(msg) : typeof e === 'function' ? thrown instanceof e : typeof e === 'object' ? msg === e.message : msg.includes(e)));
        check('toThrow', pass, () => e === undefined ? ['Received function did not throw'] : [`Expected: ${fmt(e)}`, `Received message: ${fmt(msg)}`]);
      },
    };
    m.toThrowError = m.toThrow;
    m.toBeCalled = undefined;
    return m;
  };

  const expect = (received) => {
    const base = matchers(received, false);
    base.not = matchers(received, true);
    const later = (how) => {
      const wrap = (isNot) => new Proxy({}, {
        get: (_, name) => (...args) => Promise.resolve(received).then(
          (v) => {
            if (how === 'rejects') fail(String(name), isNot, [`Received promise resolved with ${fmt(v)}`], how);
            return matchers(v, isNot, how)[name](...args);
          },
          (err) => {
            if (how === 'resolves') fail(String(name), isNot, [`Received promise rejected with ${err instanceof Error ? err.name + ': ' + err.message : fmt(err)}`], how);
            return matchers(err, isNot, how)[name](...args);
          }),
      });
      const o = wrap(false);
      return new Proxy(o, { get: (t, k) => (k === 'not' ? wrap(true) : t[k]) });
    };
    base.resolves = later('resolves');
    base.rejects = later('rejects');
    return base;
  };

  const test = (name, a, b) => {
    const fn = typeof a === 'function' ? a : b;
    const opts = typeof a === 'function' ? {} : (a || {});
    if (typeof fn !== 'function') throw new TypeError(`test(${JSON.stringify(name)}) takes a function`);
    // Inline plugins: each is { name, tier?, register }, loaded beside the
    // plugin under test from its register's own source (it closes over
    // nothing of the test file, as a module's does).
    let plugins;
    if (opts.plugins !== undefined) {
      const ok = (p) => p && typeof p.name === 'string' && p.name && typeof p.register === 'function' &&
        (p.tier === undefined || ['prepend', 'append', 'builtin', 'user'].includes(p.tier));
      // A list that is not one fails the test when it runs, not the file.
      plugins = Array.isArray(opts.plugins) && opts.plugins.every(ok)
        ? opts.plugins.map((p) => ({ name: p.name, tier: p.tier || 'user', source: Function.prototype.toString.call(p.register) }))
        : 'bad';
    }
    tests.push({ name: [...prefix, String(name)].join(' > '), fn, opts, plugins });
  };
  test.skip = () => {};
  test.todo = () => {};
  const describe = (name, fn) => {
    prefix.push(String(name));
    try { fn(); } finally { prefix.pop(); }
  };

  // $.ui.mount's handle: reads over the drawing as plain data, acts by key
  // (the Go side, internal/mods/render, runs the chain and the handlers).
  const shownText = (node) => {
    if (typeof node === 'string') return node;
    if (node === null || typeof node !== 'object') return '';
    const p = node.props || {};
    const kids = (node.children || []).map(shownText).join('');
    switch (node.type) {
      case 'Button': return kids !== '' ? kids : (p.label === undefined ? '' : String(p.label));
      case 'Link': return p.label !== undefined ? String(p.label) : String(p.href || '');
      case 'Markdown': return String(p.text || '');
      case 'Code': return String(p.source || '');
      case 'Input': return p.value === undefined ? '' : String(p.value);
      case 'Progress': {
        const fig = p.valueText !== undefined ? String(p.valueText) : (p.value !== undefined ? String(p.value) + (p.max !== undefined ? '/' + String(p.max) : '') : '');
        return [p.label === undefined ? '' : String(p.label), fig].filter((x) => x !== '').join(' ');
      }
      case 'Image': return p.alt === undefined ? '' : String(p.alt);
      default: return kids;
    }
  };
  const keyOf = (node) => {
    const p = node.props || {};
    if (p.key !== undefined) return String(p.key);
    if (node.type === 'Button') {
      if (p.label !== undefined) return String(p.label);
      const kids = node.children || [];
      if (kids.length === 1 && typeof kids[0] === 'string') return kids[0];
    }
    return undefined;
  };
  const describeEl = (node) => ({
    type: node.type, key: keyOf(node), props: Object.assign({}, node.props || {}), text: shownText(node),
    children: (node.children || []).map((c) => (typeof c === 'string' ? c : describeEl(c))),
  });
  const matches = (node, q) => {
    if (q.type !== undefined && node.type !== q.type) return false;
    if (q.key !== undefined && keyOf(node) !== q.key) return false;
    if (q.text !== undefined) {
      const t = shownText(node);
      if (q.text instanceof RegExp) { q.text.lastIndex = 0; if (!q.text.test(t)) return false; }
      else if (!t.includes(String(q.text))) return false;
    }
    return true;
  };
  const collect = (node, q, out) => {
    if (node === null || typeof node !== 'object') return out;
    if (node.type !== 'engine' && matches(node, q)) out.push(describeEl(node));
    for (const c of node.children || []) collect(c, q, out);
    return out;
  };
  const noClient = (what) => () => Promise.reject(new Error(`$.ui.mount: ${what}: no Client module runs in sxh's test kit yet`));
  const mounted = (id) => {
    const drawn = () => kit.helper('ui.mount.drawn', { id });
    const findAll = async (q) => {
      const query = q || {};
      if (query.in !== undefined) return noClient('find in')();
      return collect(await drawn(), query, []);
    };
    return Object.freeze({
      drawn,
      find: async (q) => (await findAll(q))[0],
      findAll,
      press: (t) => kit.helper('ui.mount.press', Object.assign({}, t, { id })),
      input: (t) => kit.helper('ui.mount.input', Object.assign({}, t, { id })),
      select: (t) => kit.helper('ui.mount.select', Object.assign({}, t, { id })),
      keepsBeneath: () => kit.helper('ui.mount.keepsBeneath', { id }),
      unmount: () => kit.helper('ui.mount.unmount', { id }),
      key: noClient('key'),
      pointer: noClient('pointer'),
      post: noClient('post'),
      resize: noClient('resize'),
      setWindowFocused: noClient('setWindowFocused'),
      setMotionReduced: noClient('setMotionReduced'),
      setBeneath: noClient('setBeneath'),
      advance: noClient('advance'),
    });
  };

  // $ as Claude Code: $.noun.method(e) raises noun.method.
  let called = false;
  const dollar = new Proxy({}, {
    get: (_, noun) => {
      if (typeof noun !== 'string') return undefined;
      return new Proxy({}, {
        get: (__, method) => {
          if (typeof method !== 'string') return undefined;
          const name = `${noun}.${method}`;
          if (name === 'ui.mount') {
            return async (target) => {
              called = true;
              const id = await kit.helper('ui.mount', target === undefined ? {} : target);
              return mounted(id);
            };
          }
          if (name === 'ui.press' || name === 'ui.input' || name === 'ui.select') {
            return (target) => { called = true; return kit.helper(name, target === undefined ? {} : target); };
          }
          if (name === 'turn.step') {
            return (e) => {
              called = true;
              const pull = kit.stream(name, e === undefined ? {} : e);
              return { [Symbol.asyncIterator]() { return this; }, next: () => pull(), return: (v) => Promise.resolve({ value: v, done: true }) };
            };
          }
          return (e) => { called = true; return kit.fire(name, e === undefined ? {} : e); };
        },
      });
    },
  });
  const on = (...args) => {
    if (called) throw new Error(`on(${JSON.stringify(String(args[0]))}) after the test first called $`);
    return kit.on(...args);
  };

  const mock = {
    clock(onFn, opts) {
      let t = opts && opts.now !== undefined ? Number(opts.now) : 0;
      let waits = [];
      const wait = (ms) => new Promise((resolve) => { waits.push({ at: t + ms, resolve }); });
      const flush = () => {
        waits.sort((x, y) => x.at - y.at);
        const due = waits.filter((w) => w.at <= t);
        waits = waits.filter((w) => w.at > t);
        for (const w of due) w.resolve();
      };
      onFn('clock.now', () => ({ value: t }));
      onFn('clock.sleep', async (_, e) => { await wait(e.ms); return { value: undefined }; });
      onFn('clock.after', async (_, e) => { await wait(e.ms); return { value: undefined }; });
      onFn('clock.every', async (_, e) => { await wait(e.ms); return { value: undefined }; });
      const settle = async () => { for (let i = 0; i < 20; i++) await kit.tick(); };
      return {
        now: () => t,
        set: async (v) => { t = Number(v); flush(); await settle(); },
        advance: async (ms) => {
          const end = t + ms;
          for (;;) {
            waits.sort((x, y) => x.at - y.at);
            if (!waits.length || waits[0].at > end) break;
            t = waits[0].at;
            flush();
            await settle();
          }
          t = end;
          await settle();
        },
        settle,
        sleep: wait,
      };
    },
    store(onFn, entries) {
      const m = new Map(Object.entries(entries || {}));
      const ver = new Map();
      onFn('store.get', (_, e) => (e.isVersioned ? { value: { value: m.get(e.key), version: ver.get(e.key) || (m.has(e.key) ? 1 : 0) } } : { value: m.get(e.key) }));
      onFn('store.set', (_, e) => {
        const cur = ver.get(e.key) || (m.has(e.key) ? 1 : 0);
        if (e.ifVersion !== undefined && e.ifVersion !== cur) return { value: { isSet: false, version: cur } };
        if (e.value === undefined) m.delete(e.key); else m.set(e.key, e.value);
        ver.set(e.key, cur + 1);
        return { value: e.ifVersion !== undefined ? { isSet: true, version: cur + 1 } : undefined };
      });
      onFn('store.delete', (_, e) => { const had = m.delete(e.key); ver.set(e.key, 0); return { value: e.ifVersion !== undefined ? { isDeleted: had, version: 0 } : undefined }; });
      onFn('store.keys', () => ({ value: [...m.keys()] }));
      return { get: (k) => m.get(k), entries: () => Object.fromEntries(m) };
    },
    env(onFn, vars) {
      const v = { ...(vars || {}) };
      onFn('env.get', (_, e) => ({ value: v[e.name !== undefined ? e.name : e.key] }));
      onFn('env.set', (_, e) => { v[e.name !== undefined ? e.name : e.key] = e.value; return { value: undefined }; });
      return { get: (k) => v[k] };
    },
    session(onFn) {
      const rows = [];
      onFn('session.append', (_, e) => { rows.push(e); return { value: undefined }; });
      return { appended: () => rows.slice() };
    },
  };

  const tier = (name) => {
    if (!['prepend', 'append', 'builtin', 'user'].includes(name)) throw new TypeError(`tier() takes 'prepend', 'append', 'builtin' or 'user'`);
    tierName = name;
  };

  Object.defineProperty(G, '__claudeCodeTesting', {
    value: Object.freeze({ test, describe, expect, mock, tier, AssertionError }),
    enumerable: false,
  });
  return {
    tests: () => tests.map((t) => ({ name: t.name, timeoutMs: t.opts.timeoutMs, options: t.opts.options, plugins: t.plugins })),
    tier: () => tierName,
    // Each test starts afresh: no call on $ made yet, no failure kept
    // (the file's own top level is evaluated once, as Bun's runner does).
    run: (i) => { called = false; failures.length = 0; return tests[i].fn(dollar, on); },
    failures: () => failures.map((f) => f.name + ': ' + f.message),
  };
});
