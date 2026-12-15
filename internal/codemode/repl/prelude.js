// The globals of a Code Mode script (docs/protocol/code-mode.md; the
// model reads them as TypeScript declarations, internal/codemode
// Declarations). h is the Go host (realm.go); it is not left on the
// global object.
(h) => {
  'use strict';
  const G = globalThis;
  const BuiltinError = Error;
  const BuiltinString = String;
  const isArray = Array.isArray;
  const freeze = Object.freeze;
  const jsonParse = JSON.parse;
  const jsonStringify = JSON.stringify;
  const def = (name, value) =>
    Object.defineProperty(G, name, { value, writable: true, configurable: true, enumerable: false });
  const str = (v) => (v === undefined || v === null ? '' : BuiltinString(v));

  // --- printing ---
  const show = (v, depth) => {
    if (typeof v === 'string') return v;
    if (v === undefined) return 'undefined';
    if (typeof v === 'function') return '[Function' + (v.name ? ': ' + v.name : '') + ']';
    if (typeof v === 'symbol' || typeof v === 'bigint') return BuiltinString(v);
    if (v instanceof BuiltinError) return v.stack ? BuiltinString(v.stack) : v.name + ': ' + v.message;
    if (v !== null && typeof v === 'object' && typeof v.toJSON !== 'function' && v instanceof Map) {
      return show(Object.fromEntries(v), depth);
    }
    if (v !== null && typeof v === 'object' && v instanceof Set) return show([...v], depth);
    const seen = new WeakSet();
    try {
      const s = jsonStringify(v, (k, x) => {
        if (typeof x === 'bigint') return x.toString();
        if (typeof x === 'function') return '[Function' + (x.name ? ': ' + x.name : '') + ']';
        if (x === undefined) return null;
        if (x instanceof BuiltinError) return x.name + ': ' + x.message;
        if (x !== null && typeof x === 'object') {
          if (seen.has(x)) return '[Circular]';
          seen.add(x);
        }
        return x;
      }, 2);
      return s === undefined ? BuiltinString(v) : s;
    } catch (e) {
      return '[non-serializable value]';
    }
  };
  const line = (args) => Array.prototype.map.call(args, (a) => show(a)).join(' ');
  def('log', function log(...args) { h.log(line(args)); });
  def('self', G);

  // --- console: a ring, not the output ---
  const RING = 1000;
  const ring = [];
  let dropped = 0;
  const write = (level) => (...args) => {
    const text = line(args);
    for (const l of text.split('\n')) {
      ring.push(l);
      if (ring.length > RING) { ring.shift(); dropped++; }
    }
    h.console(level, text);
  };
  def('console', freeze({
    log: write('log'), info: write('info'), debug: write('debug'), warn: write('warn'), error: write('error'),
    tail(n) { const k = n === undefined ? 20 : Math.max(0, Math.floor(+n || 0)); return ring.slice(ring.length - k).join('\n'); },
    buffer() { return ring.join('\n'); },
    dropped() { return dropped; },
  }));

  // --- preview ---
  def('preview', function preview(x, n) {
    let limit = n === undefined ? 200 : Math.floor(+n);
    if (!(limit >= 0)) limit = 200;
    let text;
    if (x && typeof x === 'object' && x[SHELL] !== undefined) {
      const o = x;
      text = (o.file ? '[' + (o.bytes === undefined ? '' : o.bytes + ' bytes, ') + 'saved to ' + o.file + ']\n\n' : '') + str(o.stdout);
    } else {
      text = x === undefined || x === null ? '' : typeof x === 'string' ? x : show(x);
    }
    return text.length <= limit ? text : text.slice(0, limit) + '…[+' + (text.length - limit) + ' chars]';
  });

  // --- timers ---
  const timer = (repeat) => (fn, ms, ...args) => {
    if (typeof fn !== 'function') throw new TypeError('the callback must be a function');
    return h.timer(() => fn(...args), +ms || 0, repeat);
  };
  def('setTimeout', timer(false));
  def('setInterval', timer(true));
  def('clearTimeout', (id) => { h.clear(+id || 0); });
  def('clearInterval', (id) => { h.clear(+id || 0); });
  def('sleep', function sleep(ms) {
    return new Promise((resolve) => { h.timer(() => resolve(), +ms || 0, false); });
  });

  // --- tools ---
  class McpToolError extends BuiltinError {
    constructor(message, detail) {
      super(message);
      this.name = 'McpToolError';
      if (detail !== undefined) this.detail = detail;
    }
  }
  const callTool = (name, input) => {
    if (input === undefined) input = {};
    return h.call(name, input).then((r) => {
      if (r.stop) throw new BuiltinError(r.error);
      if (r.error !== undefined) {
        if (r.mcp) throw new McpToolError(r.error, r.detail);
        return { error: r.error };
      }
      return r.value;
    });
  };
  const toolFns = new Map();
  const toolFn = (name) => {
    let f = toolFns.get(name);
    if (!f) {
      f = (input) => callTool(name, input);
      Object.defineProperty(f, 'name', { value: name });
      toolFns.set(name, f);
    }
    return f;
  };
  const ident = /^[A-Za-z_$][A-Za-z0-9_$]*$/;
  const defined = new Set();
  h.defineTools = (names) => {
    for (const n of names) {
      if (!ident.test(n)) continue;
      const own = Object.getOwnPropertyDescriptor(G, n);
      if (own && !defined.has(n)) continue; // a script's own global keeps its name
      def(n, toolFn(n));
      defined.add(n);
    }
  };
  def('tools', new Proxy(Object.create(null), {
    get(_, key) {
      if (key === 'list') return () => h.names();
      if (typeof key !== 'string' || !h.has(key)) return undefined;
      return toolFn(key);
    },
    has(_, key) { return key === 'list' || (typeof key === 'string' && h.has(key)); },
    ownKeys() { return ['list', ...h.names()]; },
    getOwnPropertyDescriptor(_, key) {
      if (key !== 'list' && !(typeof key === 'string' && h.has(key))) return undefined;
      return { value: key === 'list' ? () => h.names() : toolFn(key), enumerable: true, configurable: true, writable: false };
    },
    set() { return false; },
    defineProperty() { return false; },
    deleteProperty() { return false; },
  }));
  def('searchTools', async function searchTools(query, max) {
    if (typeof query !== 'string' || query.trim() === '') {
      return { error: "searchTools: pass the words to look for, e.g. searchTools('slack message')." };
    }
    return h.search(query, max === undefined ? 10 : +max || 10);
  });
  def('describeTool', async function describeTool(name) {
    if (typeof name !== 'string') return { error: 'describeTool: the name is not a string' };
    return h.describe(name);
  });
  def('running', function running() {
    return h.running().map((e) => freeze({
      id: e.id, snippet: e.snippet, ageMs: e.ageMs, state: e.state, settled: e.state === 'late', self: e.self,
      abort() {
        const problem = h.abort(e.id);
        if (problem !== '') throw new BuiltinError('eval #' + e.id + ': ' + problem);
        return true;
      },
    }));
  });

  // --- the shell ---
  const SHELL = Symbol('shell');
  const posixQuote = (s) => "'" + BuiltinString(s).split("'").join("'\\''") + "'";
  const SHELL_ERROR_FAILED = 'Command failed with exit code ';
  const SHELL_ERROR_HINT = '($ throws on a non-zero exit, as Bun.$ does; use (await $`cmd`.nothrow()).exitCode to inspect it instead)';
  class ShellOutput {
    constructor(d) {
      this.stdout = str(d.stdout);
      this.stderr = str(d.stderr);
      this.exitCode = d.exitCode === undefined ? null : d.exitCode;
      this.truncated = d.truncated === true;
      this.whole = d.whole === true;
      if (d.file !== undefined) this.file = d.file;
      if (d.bytes !== undefined) this.bytes = d.bytes;
      if (d.running !== undefined) this.running = d.running;
      if (d.error !== undefined) this.error = d.error;
      if (d.note !== undefined) this.note = d.note;
      let out = this.stdout;
      if (this.stderr) out += (out ? '\n' : '') + '[stderr] ' + this.stderr;
      if (this.error) out += (out ? '\n' : '') + '[error] ' + this.error;
      if (this.exitCode !== 0 && this.exitCode !== null) out += (out ? '\n' : '') + '[exit ' + this.exitCode + ']';
      this.output = out;
      Object.defineProperty(this, SHELL, { value: true });
    }
    text() { if (this.running) throw new ShellError(this); return this.stdout; }
    lines() { return this.text().split('\n'); }
    json() { return jsonParse(this.text()); }
    toString() { return this.output; }
    toJSON() { return this.output; }
  }
  class ShellError extends BuiltinError {
    constructor(out) {
      const t = out.output;
      const tail = t.length > 4000 ? '...' + t.slice(t.length - 4000) : t;
      super(out.running !== undefined
        ? tail + '\n(text(), lines() and json() read the output of a command that has exited. This one has not, so there is none yet: .running on the awaited $ names the task and the file)'
        : out.exitCode === null && out.error
          ? out.error
          : SHELL_ERROR_FAILED + out.exitCode + (tail ? ':\n' + tail : '') + '\n' + SHELL_ERROR_HINT);
      this.name = 'ShellError';
      this.stdout = out.stdout;
      this.stderr = out.stderr;
      this.exitCode = out.exitCode;
      if (out.running !== undefined) this.running = out.running;
      if (out.truncated) this.truncated = true;
    }
  }
  const render = (strings, values) => {
    let cmd = '';
    for (let i = 0; i < strings.length; i++) {
      cmd += strings.raw ? strings.raw[i].replace(/\\([`$])/g, '$1') : strings[i];
      if (i < values.length) {
        const v = values[i];
        if (v !== null && typeof v === 'object' && !isArray(v) && Object.keys(v).length === 1 && typeof v.raw === 'string') {
          cmd += v.raw;
        } else if (isArray(v)) {
          cmd += v.map(posixQuote).join(' ');
        } else if (typeof v === 'number' || typeof v === 'boolean') {
          cmd += BuiltinString(v);
        } else if (v && typeof v === 'object' && v[SHELL] !== undefined) {
          cmd += posixQuote(v.stdout);
        } else {
          if (v === undefined || v === null) {
            throw new BuiltinError('$ did not run this command: a ${} value is ' + v + ".\nFind out why first: an earlier script may have stopped before assigning the variable, or a field or regex group is missing. If the argument is optional, write ${x ?? []} to omit it or ${x ?? ''} for an empty one.");
          }
          cmd += posixQuote(v);
        }
      }
    }
    return cmd;
  };
  const start = (command, timeout) => {
    let nothrow = false, ms = timeout, cwd, env, begun = false;
    const p = (async () => {
      await undefined;
      begun = true;
      let cmd = BuiltinString(command);
      if (env !== undefined) {
        if (typeof env !== 'object' || env === null || isArray(env)) {
          throw new BuiltinError('$ did not run this command: .env() takes an object of variable names and values. Pass an object like { NAME: "value" }.');
        }
        const names = Object.keys(env);
        for (const k of names) {
          if (!/^[A-Za-z_][A-Za-z0-9_]*$/.test(k)) {
            throw new BuiltinError('$ did not run this command: the .env() key ' + jsonStringify(k) + ' is not a shell variable name (ASCII letters, digits and underscores, not starting with a digit). Rename the key.');
          }
        }
        if (names.length > 0) cmd = 'export ' + names.map((k) => k + '=' + posixQuote(env[k])).join(' ') + '; ' + cmd;
      }
      if (cwd !== undefined) cmd = 'cd ' + posixQuote(cwd) + ' && ' + cmd;
      const r = await h.sh(cmd, ms === undefined ? 0 : +ms || 0);
      const out = new ShellOutput(r);
      if (out.exitCode !== 0 && !nothrow && out.running === undefined && out.note === undefined) {
        throw new ShellError(out);
      }
      return out;
    })();
    p.then(undefined, () => {});
    const late = () => { if (begun) throw new BuiltinError('[$ did not run a command: a modifier such as .cwd() or .env() came too late]'); };
    const chain = (f) => (...a) => { late(); f(...a); return p; };
    p.nothrow = chain(() => { nothrow = true; });
    p.throws = chain((b) => { nothrow = !b; });
    p.quiet = chain(() => {});
    p.timeout = chain((n) => { ms = +n; });
    p.cwd = chain((d) => { cwd = BuiltinString(d); });
    p.env = chain((e) => { env = e; });
    const reader = (f) => () => { const r = p.then((o) => f(o)); r.then(undefined, () => {}); return r; };
    p.text = reader((o) => o.text());
    p.lines = reader((o) => o.lines());
    p.json = reader((o) => o.json());
    return p;
  };
  const $ = function $(first, ...values) {
    if (isArray(first) && Object.prototype.hasOwnProperty.call(first, 'raw')) {
      return start(render(first, values), undefined);
    }
    return start(first, values[0]);
  };
  Object.defineProperty($, 'escape', { value: (s) => posixQuote(s) });
  Object.defineProperty($, 'ShellError', { value: ShellError });
  def('$', $);

  // --- files ---
  const badText = (v, who) => {
    const kind = v === null ? 'null' : isArray(v) ? 'array' : typeof v;
    return kind === 'undefined' || kind === 'null' || kind === 'function' || kind === 'array' || kind === 'object'
      ? who + ' must be a string (got ' + kind + '). Nothing was written.'
      : undefined;
  };
  const count = (hay, needle) => {
    if (needle.length === 0) return 0;
    let n = 0, at = hay.indexOf(needle);
    while (at !== -1) { n++; at = hay.indexOf(needle, at + needle.length); }
    return n;
  };
  const fail = (soft, message, replacements) => {
    if (soft) return { ok: false, replacements, error: message };
    throw new BuiltinError(message);
  };
  const readText = async (p) => {
    const r = await h.read(p);
    if (r.missing) throw new BuiltinError(p + ': no such file');
    if (r.error !== undefined) throw new BuiltinError(r.error);
    return r.content;
  };
  def('edit', async function edit(path, a, b, c) {
    const p = str(path);
    let bad = badText(path, 'edit: the path');
    const batch = isArray(a);
    const opts = (batch ? b : c) || {};
    const all = opts.all === true, soft = opts.soft === true;
    const pairs = batch ? a.map((pair, i) => {
      if (!isArray(pair) || pair.length !== 2) { bad = bad || 'edit: edit ' + (i + 1) + ' must be [old, new]'; return ['', '']; }
      bad = bad || badText(pair[0], 'edit: the old text of edit ' + (i + 1)) || badText(pair[1], 'edit: the new text of edit ' + (i + 1));
      return [str(pair[0]), str(pair[1])];
    }) : [[str(a), str(b)]];
    if (!batch) bad = bad || badText(a, 'edit: the old text') || badText(b, 'edit: the new text');
    if (bad !== undefined) return fail(soft, bad, 0);
    let text;
    const counts = [];
    try { text = await readText(p); } catch (e) { return fail(soft, 'edit: ' + e.message, 0); }
    for (let i = 0; i < pairs.length; i++) {
      const [o, n] = pairs[i];
      const which = batch ? 'edit ' + (i + 1) + ' of ' + pairs.length : 'edit';
      if (o.length === 0) return fail(soft, which + ': old text is empty; the file is untouched', 0);
      if (o === n) continue;
      const m = count(text, o);
      if (m === 0) return fail(soft, which + ': text not found in ' + p + (batch ? ' (after the edits before it)' : '') + '; the file is untouched.\nText: ' + o, 0);
      if (m > 1 && !all) return fail(soft, which + ': found ' + m + ' matches in ' + p + ', and an edit must match exactly once; the file is untouched. Pass {all: true} to replace every match, or give more surrounding text.', 0);
      counts[i] = all ? m : 1;
      text = all ? text.split(o).join(n) : text.replace(o, () => n);
    }
    let done = 0, applied = 0;
    for (let i = 0; i < pairs.length; i++) {
      const [o, n] = pairs[i];
      if (o === n) continue;
      const r = await h.call('Edit', { file_path: p, old_string: o, new_string: n, replace_all: all });
      if (r.error !== undefined || r.stop) {
        if (r.stop) throw new BuiltinError(r.error);
        return fail(soft, (batch ? 'edit ' + (i + 1) + ' of ' + pairs.length + ' failed after ' + applied + ' were applied: ' : '') + r.error, done);
      }
      done += counts[i] || 1;
      applied++;
    }
    return { ok: true, replacements: done };
  });
  def('write', async function write(path, content) {
    const bad = badText(path, 'write: the path') || badText(content, 'write: the content');
    if (bad !== undefined) throw new BuiltinError(bad);
    await h.read(str(path), true);
    const r = await h.call('Write', { file_path: str(path), content: str(content) });
    if (r.stop || r.error !== undefined) throw new BuiltinError(r.error);
    return h.bytes(str(content));
  });
  def('file', function file(path) {
    const p = str(path);
    return freeze({
      name: p,
      async text() { return readText(p); },
      async json() { return jsonParse(await readText(p)); },
      async lines() { return (await readText(p)).split('\n'); },
      async exists() {
        const r = await h.read(p, true);
        if (r.missing) return false;
        if (r.error !== undefined) throw new BuiltinError(r.error);
        return true;
      },
      async slice(offset, limit) {
        const lines = (await readText(p)).split('\n');
        const from = offset === undefined ? 0 : Math.max(0, Math.floor(+offset) - 1);
        const to = limit === undefined ? lines.length : from + Math.max(0, Math.floor(+limit));
        return lines.slice(from, to).join('\n');
      },
    });
  });

  // --- settling a script ---
  const thenable = (v) => v !== null && (typeof v === 'object' || typeof v === 'function') && typeof v.then === 'function';
  h.settle = async (p) => {
    let v = await p;
    if (thenable(v)) v = await v;
    if (v !== null && typeof v === 'object' && !isArray(v) && !(v instanceof ShellOutput)) {
      const keys = Object.keys(v);
      if (keys.some((k) => thenable(v[k]))) {
        const out = {};
        for (const k of keys) out[k] = thenable(v[k]) ? await v[k] : v[k];
        v = out;
      }
    }
    return v === undefined ? undefined : show(v);
  };
  h.show = show;

  // --- sealing ---
  for (const n of ['Object', 'Array', 'Function', 'Promise', 'Error', 'TypeError', 'RangeError', 'SyntaxError',
    'ReferenceError', 'EvalError', 'URIError', 'JSON', 'Math', 'Reflect', 'Proxy', 'Symbol', 'String', 'Number',
    'Boolean', 'RegExp', 'Date', 'Map', 'Set', 'WeakMap', 'WeakSet']) {
    if (G[n] !== undefined) freeze(G[n]);
  }
};
