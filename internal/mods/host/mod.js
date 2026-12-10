((host) => {
  'use strict';
  const G = globalThis;
  const hide = (name, value) =>
    Object.defineProperty(G, name, { value, writable: false, configurable: true, enumerable: false });

  // JSX: classic runtime against h and Fragment. Elements are plain data;
  // a function tag (a constructor from $.ui.resolve, or the module's own
  // component) is called with its props, children under props.children.
  const flat = (list, out) => {
    for (const c of list) {
      if (Array.isArray(c)) flat(c, out);
      else if (c === null || c === undefined || c === false || c === true) continue;
      else out.push(typeof c === 'number' ? String(c) : c);
    }
    return out;
  };
  function h(tag, props, ...children) {
    const kids = flat(children, []);
    if (typeof tag === 'function') {
      const p = Object.assign({}, props || {});
      if (kids.length > 0) p.children = kids;
      return tag(p);
    }
    const p = Object.assign({}, props || {});
    const el = { type: String(tag), props: p };
    if (kids.length > 0) el.children = kids;
    return el;
  }
  function Fragment(props) {
    const kids = flat([props && props.children], []);
    return { type: 'Box', props: { flexDirection: 'column' }, children: kids };
  }
  hide('h', h);
  hide('Fragment', Fragment);

  // The 'claude-code' helpers: atom, derive, memberOf, read, update.
  const isAtom = (s) => s !== null && typeof s === 'object' && s.__kind === 'atom';
  const isDerived = (s) => s !== null && typeof s === 'object' && s.__kind === 'derived';
  const refOf = (r) => {
    if (r === null || typeof r !== 'object' || typeof r.plugin !== 'string' || typeof r.key !== 'string') {
      throw new TypeError('a state reference is { plugin, key } with string literals');
    }
    const out = { plugin: r.plugin, key: r.key };
    if (r.id !== undefined) out.id = String(r.id);
    return out;
  };
  function atom(ref, initial, options) {
    const a = { __kind: 'atom', ref: Object.freeze(refOf(ref)), initial };
    if (options !== undefined) {
      if (options === null || typeof options.shape !== 'string') throw new TypeError('atom options take { shape: string }');
      a.shape = options.shape;
    }
    return Object.freeze(a);
  }
  function derive(sources, compute) {
    if (!Array.isArray(sources) || typeof compute !== 'function') throw new TypeError('derive takes (sources, compute)');
    return Object.freeze({ __kind: 'derived', sources: Object.freeze([...sources]), compute });
  }
  function memberOf(family, e) {
    const id = e && e.requestId;
    if (id === undefined) throw new TypeError('memberOf takes the event being drawn (e.requestId)');
    if (isAtom(family)) {
      const a = { __kind: 'atom', ref: Object.freeze({ ...family.ref, id: String(id) }), initial: family.initial };
      if (family.shape !== undefined) a.shape = family.shape;
      return Object.freeze(a);
    }
    return Object.freeze({ ...refOf(family), id: String(id) });
  }
  const shapeArg = (a) => (a.shape === undefined ? a.ref : { ...a.ref, shape: a.shape });
  const fits = (a, got) => a.shape === undefined || got.shape === a.shape;
  async function read($, source) {
    if (isAtom(source)) {
      const got = await $.state.get(shapeArg(source));
      if (got === undefined || got === null || got.version === 0 || got.value === undefined || !fits(source, got)) return source.initial;
      return got.value;
    }
    if (isDerived(source)) {
      const values = [];
      for (const s of source.sources) values.push(await read($, s));
      return source.compute(...values);
    }
    const got = await $.state.get(refOf(source));
    return got === undefined || got === null ? undefined : got.value;
  }
  async function update($, target, change, options) {
    const atomic = isAtom(target);
    const ref = atomic ? target.ref : refOf(target);
    for (let attempt = 0; attempt < 100; attempt++) {
      const got = (await $.state.get(atomic ? shapeArg(target) : ref)) || { version: 0 };
      let current = got.value;
      if (atomic && (got.version === 0 || current === undefined || !fits(target, got))) current = target.initial;
      const next = change(current);
      const opts = { ifVersion: got.version || 0 };
      if (options && options.lasts !== undefined) opts.lasts = options.lasts;
      if (atomic && target.shape !== undefined) opts.shape = target.shape;
      const set = await $.state.set(ref, next, opts);
      if (set === undefined || set === null || set.isSet !== false) return next;
    }
    throw new Error(`update: ${ref.plugin}.${ref.key} kept changing under the write`);
  }
  hide('__claudeCode', Object.freeze({ atom, derive, memberOf, read, update }));

  // Then-helper the host uses to observe a value or a promise.
  hide('__sxhThen', (v, ok, fail) => { Promise.resolve(v).then(ok, fail); });
  // Makes a host object an async iterable of itself.
  hide('__sxhAsyncIterable', (o) => { o[Symbol.asyncIterator] = function () { return this; }; return o; });
  // Async iteration helper for streaming hooks.
  hide('__sxhIter', (v) => {
    if (v && typeof v[Symbol.asyncIterator] === 'function') return v[Symbol.asyncIterator]();
    if (v && typeof v[Symbol.iterator] === 'function') return v[Symbol.iterator]();
    return undefined;
  });
});
