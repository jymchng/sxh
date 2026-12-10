((host, opts) => {
  'use strict';
  const G = globalThis;
  const def = (name, value) =>
    Object.defineProperty(G, name, { value, writable: true, configurable: true, enumerable: false });

  // DOMException, as the web APIs below throw it.
  class DOMException extends Error {
    constructor(message = '', name = 'Error') {
      super(message);
      Object.defineProperty(this, 'name', { value: name, writable: true, configurable: true });
    }
  }
  def('DOMException', DOMException);

  // Event and EventTarget, enough for AbortSignal.
  class Event {
    constructor(type) { this.type = String(type); this.target = null; this.defaultPrevented = false; }
    preventDefault() { this.defaultPrevented = true; }
  }
  const listeners = new WeakMap();
  class EventTarget {
    addEventListener(type, fn, options) {
      if (typeof fn !== 'function' && !(fn && typeof fn.handleEvent === 'function')) return;
      let m = listeners.get(this);
      if (!m) { m = new Map(); listeners.set(this, m); }
      let list = m.get(type);
      if (!list) { list = []; m.set(type, list); }
      if (list.some(l => l.fn === fn)) return;
      const once = typeof options === 'object' && options !== null && !!options.once;
      list.push({ fn, once });
      if (typeof options === 'object' && options !== null && options.signal) {
        options.signal.addEventListener('abort', () => this.removeEventListener(type, fn), { once: true });
      }
    }
    removeEventListener(type, fn) {
      const list = listeners.get(this)?.get(type);
      if (!list) return;
      const i = list.findIndex(l => l.fn === fn);
      if (i >= 0) list.splice(i, 1);
    }
    dispatchEvent(event) {
      event.target = this;
      const list = listeners.get(this)?.get(event.type);
      const handler = this['on' + event.type];
      if (typeof handler === 'function') {
        try { handler.call(this, event); } catch (err) { reportError(err); }
      }
      if (!list) return true;
      for (const l of [...list]) {
        if (l.once) this.removeEventListener(event.type, l.fn);
        try {
          if (typeof l.fn === 'function') l.fn.call(this, event);
          else l.fn.handleEvent(event);
        } catch (err) { reportError(err); }
      }
      return !event.defaultPrevented;
    }
  }
  const reportError = (err) => { try { host.log('error', String(err && err.stack || err)); } catch {} };
  def('Event', Event);
  def('EventTarget', EventTarget);

  // AbortController and AbortSignal.
  const signals = new WeakMap();
  const mkSignal = () => {
    const s = Object.create(AbortSignal.prototype);
    signals.set(s, { aborted: false, reason: undefined });
    return s;
  };
  class AbortSignal extends EventTarget {
    constructor() { super(); throw new TypeError('Illegal constructor'); }
    get aborted() { return signals.get(this).aborted; }
    get reason() { return signals.get(this).reason; }
    throwIfAborted() { if (this.aborted) throw this.reason; }
    static abort(reason) {
      const s = mkSignal();
      abortSignal(s, reason);
      return s;
    }
    static any(list) {
      const s = mkSignal();
      for (const one of list) {
        if (one.aborted) { abortSignal(s, one.reason); return s; }
      }
      for (const one of list) one.addEventListener('abort', () => abortSignal(s, one.reason), { once: true });
      return s;
    }
  }
  AbortSignal.prototype.onabort = null;
  const abortSignal = (s, reason) => {
    const st = signals.get(s);
    if (st.aborted) return;
    st.aborted = true;
    st.reason = reason === undefined ? new DOMException('This operation was aborted', 'AbortError') : reason;
    s.dispatchEvent(new Event('abort'));
  };
  class AbortController {
    constructor() { Object.defineProperty(this, 'signal', { value: mkSignal(), enumerable: true }); }
    abort(reason) { abortSignal(this.signal, reason); }
  }
  def('AbortSignal', AbortSignal);
  def('AbortController', AbortController);

  // TextEncoder and TextDecoder (UTF-8).
  class TextEncoder {
    get encoding() { return 'utf-8'; }
    encode(s = '') { return new Uint8Array(host.encode(String(s))); }
    encodeInto(s, dest) {
      const b = this.encode(s);
      const n = Math.min(b.length, dest.length);
      dest.set(b.subarray(0, n));
      return { read: n === b.length ? String(s).length : undefined, written: n };
    }
  }
  class TextDecoder {
    constructor(label = 'utf-8', options = {}) {
      const l = String(label).toLowerCase();
      if (l !== 'utf-8' && l !== 'utf8' && l !== 'unicode-1-1-utf-8') throw new RangeError(`The "${label}" encoding is not supported`);
      this.fatal = !!options.fatal;
      this.ignoreBOM = !!options.ignoreBOM;
    }
    get encoding() { return 'utf-8'; }
    decode(input) {
      if (input === undefined) return '';
      let s = host.decode(input, this.fatal);
      if (!this.ignoreBOM && s.charCodeAt(0) === 0xfeff) s = s.slice(1);
      return s;
    }
  }
  def('TextEncoder', TextEncoder);
  def('TextDecoder', TextDecoder);

  // base64.
  def('btoa', (s) => {
    s = String(s);
    const b = new Uint8Array(s.length);
    for (let i = 0; i < s.length; i++) {
      const c = s.charCodeAt(i);
      if (c > 255) throw new DOMException('Invalid character', 'InvalidCharacterError');
      b[i] = c;
    }
    return host.b64enc(b, false, false);
  });
  def('atob', (s) => {
    const b = new Uint8Array(host.b64dec(String(s), false));
    let out = '';
    for (let i = 0; i < b.length; i++) out += String.fromCharCode(b[i]);
    return out;
  });
  if (!Uint8Array.fromBase64) {
    Object.defineProperty(Uint8Array, 'fromBase64', {
      value: (s, o = {}) => new Uint8Array(host.b64dec(String(s), o.alphabet === 'base64url')),
      writable: true, configurable: true,
    });
  }
  if (!Uint8Array.prototype.toBase64) {
    Object.defineProperty(Uint8Array.prototype, 'toBase64', {
      value(o = {}) { return host.b64enc(this, o.alphabet === 'base64url', !!o.omitPadding); },
      writable: true, configurable: true,
    });
  }

  // URLSearchParams and URL.
  const enc = (s) => host.encodeQuery(String(s));
  const dec = (s) => host.decodeQuery(String(s));
  const lists = new WeakMap();
  class URLSearchParams {
    constructor(init = '') {
      const list = [];
      lists.set(this, list);
      if (typeof init === 'string') {
        if (init.startsWith('?')) init = init.slice(1);
        for (const part of init.split('&')) {
          if (part === '') continue;
          const i = part.indexOf('=');
          list.push(i < 0 ? [dec(part), ''] : [dec(part.slice(0, i)), dec(part.slice(i + 1))]);
        }
      } else if (init && typeof init[Symbol.iterator] === 'function') {
        for (const [k, v] of init) list.push([String(k), String(v)]);
      } else if (init && typeof init === 'object') {
        for (const k of Object.keys(init)) list.push([k, String(init[k])]);
      }
    }
    get size() { return lists.get(this).length; }
    append(k, v) { lists.get(this).push([String(k), String(v)]); this._update(); }
    delete(k) { const l = lists.get(this); for (let i = l.length - 1; i >= 0; i--) if (l[i][0] === String(k)) l.splice(i, 1); this._update(); }
    get(k) { const e = lists.get(this).find(e => e[0] === String(k)); return e ? e[1] : null; }
    getAll(k) { return lists.get(this).filter(e => e[0] === String(k)).map(e => e[1]); }
    has(k) { return lists.get(this).some(e => e[0] === String(k)); }
    set(k, v) {
      const l = lists.get(this);
      const i = l.findIndex(e => e[0] === String(k));
      if (i < 0) l.push([String(k), String(v)]);
      else { l[i][1] = String(v); for (let j = l.length - 1; j > i; j--) if (l[j][0] === String(k)) l.splice(j, 1); }
      this._update();
    }
    sort() { lists.get(this).sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0)); this._update(); }
    forEach(fn, self) { for (const [k, v] of lists.get(this)) fn.call(self, v, k, this); }
    *entries() { yield* lists.get(this).map(e => [e[0], e[1]]); }
    *keys() { for (const e of lists.get(this)) yield e[0]; }
    *values() { for (const e of lists.get(this)) yield e[1]; }
    [Symbol.iterator]() { return this.entries(); }
    toString() { return lists.get(this).map(([k, v]) => enc(k) + '=' + enc(v)).join('&'); }
    _update() { const u = this._url; if (u) { const s = this.toString(); u._parts.search = s ? '?' + s : ''; } }
  }
  Object.defineProperty(URLSearchParams.prototype, '_update', { enumerable: false });
  def('URLSearchParams', URLSearchParams);

  class URL {
    constructor(url, base) {
      const p = host.parseURL(String(url), base === undefined ? undefined : String(base));
      Object.defineProperty(this, '_parts', { value: p, writable: true });
      const sp = new URLSearchParams(p.search);
      Object.defineProperty(sp, '_url', { value: this });
      Object.defineProperty(this, '_sp', { value: sp });
    }
    static canParse(url, base) { try { new URL(url, base); return true; } catch { return false; } }
    static parse(url, base) { try { return new URL(url, base); } catch { return null; } }
    get protocol() { return this._parts.protocol; }
    get username() { return this._parts.username; }
    get password() { return this._parts.password; }
    get hostname() { return this._parts.hostname; }
    set hostname(v) { this._parts.hostname = String(v); }
    get port() { return this._parts.port; }
    set port(v) { this._parts.port = String(v); }
    get host() { return this._parts.port ? this._parts.hostname + ':' + this._parts.port : this._parts.hostname; }
    get origin() { return this._parts.special && this.protocol !== 'file:' ? this.protocol + '//' + this.host : 'null'; }
    get pathname() { return this._parts.pathname; }
    set pathname(v) { v = String(v); this._parts.pathname = v.startsWith('/') ? v : '/' + v; }
    get search() { return this._parts.search === '?' ? '' : this._parts.search; }
    set search(v) {
      v = String(v);
      this._parts.search = v === '' ? '' : v.startsWith('?') ? v : '?' + v;
      const l = lists.get(this._sp);
      l.length = 0;
      for (const e of new URLSearchParams(this._parts.search)) l.push(e);
    }
    get searchParams() { return this._sp; }
    get hash() { return this._parts.hash === '#' ? '' : this._parts.hash; }
    set hash(v) { v = String(v); this._parts.hash = v === '' ? '' : v.startsWith('#') ? v : '#' + v; }
    get href() {
      const p = this._parts;
      if (p.opaque) return p.protocol + p.opaque + this.search + this.hash;
      const auth = p.username ? p.username + (p.password ? ':' + p.password : '') + '@' : '';
      const slashes = p.special || this.host ? '//' : '';
      return p.protocol + slashes + auth + this.host + p.pathname + this.search + this.hash;
    }
    set href(v) { const u = new URL(v); this._parts = u._parts; this.search = u.search; }
    toString() { return this.href; }
    toJSON() { return this.href; }
  }
  def('URL', URL);

  // crypto.
  const subtle = {
    digest(alg, data) {
      const name = typeof alg === 'string' ? alg : alg && alg.name;
      try { return Promise.resolve(host.digest(String(name), data)); } catch (err) { return Promise.reject(err); }
    },
  };
  const crypto = {
    getRandomValues(arr) {
      if (!ArrayBuffer.isView(arr)) throw new TypeError('getRandomValues takes an integer typed array');
      if (arr.byteLength > 65536) throw new DOMException('The ArrayBufferView byte length exceeds 65536', 'QuotaExceededError');
      new Uint8Array(arr.buffer, arr.byteOffset, arr.byteLength).set(new Uint8Array(host.random(arr.byteLength)));
      return arr;
    },
    randomUUID() {
      const b = new Uint8Array(host.random(16));
      b[6] = (b[6] & 0x0f) | 0x40;
      b[8] = (b[8] & 0x3f) | 0x80;
      const h = Array.from(b, x => x.toString(16).padStart(2, '0')).join('');
      return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`;
    },
    subtle,
  };
  def('crypto', crypto);

  // structuredClone over plain data, Maps, Sets, Dates, RegExps and
  // typed arrays; functions and symbols throw as the web's does.
  const clone = (v, seen) => {
    if (v === null || typeof v !== 'object') {
      if (typeof v === 'function' || typeof v === 'symbol') throw new DOMException(`${String(v)} could not be cloned.`, 'DataCloneError');
      return v;
    }
    if (seen.has(v)) return seen.get(v);
    let out;
    if (Array.isArray(v)) { out = []; seen.set(v, out); for (let i = 0; i < v.length; i++) out[i] = clone(v[i], seen); return out; }
    if (v instanceof Date) return new Date(v.getTime());
    if (v instanceof RegExp) return new RegExp(v.source, v.flags);
    if (v instanceof Map) { out = new Map(); seen.set(v, out); for (const [k, x] of v) out.set(clone(k, seen), clone(x, seen)); return out; }
    if (v instanceof Set) { out = new Set(); seen.set(v, out); for (const x of v) out.add(clone(x, seen)); return out; }
    if (v instanceof ArrayBuffer) return v.slice(0);
    if (ArrayBuffer.isView(v)) return new v.constructor(v);
    if (v instanceof Error) { out = new v.constructor(v.message); seen.set(v, out); return out; }
    out = {};
    seen.set(v, out);
    for (const k of Object.keys(v)) out[k] = clone(v[k], seen);
    return out;
  };
  def('structuredClone', (v) => clone(v, new Map()));
  def('queueMicrotask', (fn) => { if (typeof fn !== 'function') throw new TypeError('queueMicrotask takes a function'); Promise.resolve().then(fn); });

  if (opts.console) {
    const show = (args) => args.map(a => {
      if (typeof a === 'string') return a;
      try { const s = JSON.stringify(a); if (s !== undefined) return s; } catch {}
      return String(a);
    }).join(' ');
    const c = {};
    for (const level of ['log', 'info', 'warn', 'error', 'debug']) c[level] = (...a) => host.log(level, show(a));
    def('console', c);
  }

  if (opts.noCodeGen) {
    const refuse = () => { throw new EvalError('Code generation from strings disallowed for this context'); };
    def('eval', function () { refuse(); });
    const fnProtos = [
      Function.prototype,
      Object.getPrototypeOf(function* () {}),
      Object.getPrototypeOf(async function () {}),
    ];
    for (const proto of fnProtos) {
      const Blocked = function Function() { refuse(); };
      Blocked.prototype = proto;
      Object.defineProperty(proto, 'constructor', { value: Blocked, writable: true, configurable: true });
      if (proto === Function.prototype) def('Function', Blocked);
    }
  }
});
