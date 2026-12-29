package workflow

// The script realm's JavaScript side (Claude Code 2.1.337's sandbox
// set-up, the parts that are plain JavaScript): the Date and
// Math.random shims, console, the agent() front (option checks and the
// canonical options of the cache key), parallel() and pipeline(). __h
// holds the host hooks (runtime.go).

const dateShim = `(() => {
      'use strict';
      const NOW_ERR = "Date.now() / new Date() are unavailable in workflow scripts (breaks resume). Stamp results after the workflow returns, or pass timestamps via args.";
      const RANDOM_ERR = "Math.random() is unavailable in workflow scripts (breaks resume). For N independent samples, include the index in the agent label or prompt.";
      Math.random = function random() { throw new Error(RANDOM_ERR) };
      const RealDate = Date;
      RealDate.now = function now() { throw new Error(NOW_ERR) };
      function ShimDate(...a) {
        if (!new.target) throw new Error(NOW_ERR);
        if (a.length === 0) throw new Error(NOW_ERR);
        return Reflect.construct(RealDate, a, new.target);
      }
      ShimDate.now = RealDate.now;
      ShimDate.parse = RealDate.parse;
      ShimDate.UTC = RealDate.UTC;
      ShimDate.prototype = RealDate.prototype;
      RealDate.prototype.constructor = ShimDate;
      Object.freeze(RealDate);
      globalThis.Date = ShimDate;
    })()`

const prelude = `((__h) => {
  'use strict';
  const toStr = (v) => {
    if (v == null || (typeof v !== 'object' && typeof v !== 'function')) return String(v);
    return '[' + typeof v + ']';
  };
  const showArg = (y) => {
    if (typeof y === 'string') return y;
    if (y !== null && typeof y === 'object') {
      try { const s = JSON.stringify(y); if (s !== undefined) return s; } catch {}
      return '[' + typeof y + ']';
    }
    try { return String(y); } catch { return '<unprintable>'; }
  };
  const mkConsole = (log) => {
    const s = (pre) => (...y) => { log(pre + y.map(showArg).join(' ')); };
    return Object.freeze({ __proto__: null, log: s(''), info: s(''), debug: s(''), error: s('[error] '), warn: s('[warn] ') });
  };
  const SPAWN = (msg) => { const e = new Error(msg); return e; };
  const unique = (a) => Array.from(new Set(a));
  const norm = (e) => {
    if (e == null) return undefined;
    const o = e.disallowedTools;
    if (o !== undefined) {
      if (!Array.isArray(o) || o.some((T) => typeof T !== 'string' || T === '' || T !== T.trim())) {
        throw SPAWN("agent() opts.disallowedTools must be an array of non-empty tool-name strings (e.g. ['Bash', 'Write']); got " +
          (Array.isArray(o) ? 'an array with non-string, empty, or whitespace-padded entries' : typeof o) +
          '. Refusing the spawn rather than running it un-narrowed.');
      }
    }
    const g = o && o.length ? unique(o).sort() : undefined;
    const s = e.bashCommandClamp;
    if (s !== undefined) {
      if (!Array.isArray(s) || s.some((T) => typeof T !== 'string' || T === '' || T !== T.trim())) {
        throw SPAWN('agent() opts.bashCommandClamp must be an array of non-empty strings; got ' +
          (Array.isArray(s) ? 'an array with non-string, empty, or whitespace-padded entries' : typeof s) +
          '. Refusing the spawn rather than running it un-clamped.');
      }
    }
    const h = s && s.length ? unique(s).sort() : undefined;
    for (const T of h || []) {
      const m = /^([^(]*)\(([\s\S]*)\)$/.exec(T);
      const R = m ? m[1] : T;
      const I = m ? m[2] : undefined;
      if (R !== 'Bash' || I === undefined || I === '' || I !== I.trim()) {
        throw SPAWN("agent() opts.bashCommandClamp entry '" + T + "' must be a 'Bash(<command or prefix>)' permission rule (tool name case-sensitive, non-empty content with no leading/trailing whitespace inside the parens); it parses to tool '" + R + "'" +
          (I === undefined || I === '' ? ' with no rule content' : I !== I.trim() ? ' with whitespace-padded rule content' : '') +
          '. Refusing the spawn rather than running it with an inert clamp entry.');
      }
    }
    const y = e.sharedHeadLength;
    if (y !== undefined && (!Number.isSafeInteger(y) || Number(y) < 0)) {
      throw SPAWN('agent() opts.sharedHeadLength must be a whole number of characters, 0 or more (for example head.length). Pass one, or leave the option out.');
    }
    return { label: e.label, phase: e.phase, schema: e.schema, stallMs: e.stallMs, model: e.model, effort: e.effort,
      isolation: e.isolation, agentType: e.agentType, disallowedTools: g, bashCommandClamp: h, sharedHeadLength: e.sharedHeadLength };
  };
  const canon = (e) => {
    if (!e) return '{}';
    const o = {};
    for (const k of ['schema', 'model', 'effort', 'isolation', 'agentType', 'disallowedTools', 'bashCommandClamp']) {
      const v = e[k];
      if (v === undefined || typeof v === 'function') continue;
      o[k] = v;
    }
    const s = (h) => {
      if (typeof h === 'function') return undefined;
      if (Array.isArray(h)) {
        const y = []; const T = h.length; const R = Number.isSafeInteger(T) ? T : 0;
        for (let I = 0; I < R; I++) y[I] = s(h[I]);
        return y;
      }
      if (h !== null && typeof h === 'object') {
        const y = {};
        for (const T of Object.keys(h).sort()) { if (T === '__proto__') continue; y[T] = s(h[T]); }
        return y;
      }
      return h;
    };
    return JSON.stringify(s(o));
  };
  const field = (n, k) => (n && n[k] != null ? String(n[k]) : undefined);
  const mkAgent = (forcedPhase) => function agent(P, B) {
    let n;
    try { n = norm(B); } catch (err) { return Promise.reject(err); }
    if (forcedPhase !== undefined) n = Object.assign({}, n || {}, { phase: forcedPhase });
    let schemaJSON;
    if (n && n.schema !== null && typeof n.schema === 'object') {
      try { schemaJSON = JSON.stringify(n.schema); } catch (err) { return Promise.reject(err); }
    }
    return __h.agent(toStr(P), canon(n), {
      label: field(n, 'label'), phase: field(n, 'phase'), schema: schemaJSON, model: field(n, 'model'),
      effort: field(n, 'effort'), isolation: field(n, 'isolation'), agentType: field(n, 'agentType'),
      disallowedTools: n && n.disallowedTools, bashCommandClamp: n && n.bashCommandClamp,
      sharedHeadLength: n && n.sharedHeadLength, stallMs: n && n.stallMs != null ? Number(n.stallMs) : undefined,
    });
  };
  const errInfo = (r) => {
    let name = 'Error', msg = '<unprintable thrown value>';
    try {
      if (r !== null && typeof r === 'object') {
        if (typeof r.name === 'string') name = r.name;
        if (typeof r.message === 'string') msg = r.message;
      } else msg = String(r);
    } catch {}
    return { name, msg };
  };
  const MAX_ITEMS = 4096;
  const items = (a, what) => {
    const t = a.length;
    if (typeof t !== 'number' || !Number.isSafeInteger(t)) throw new Error('array length is not a safe integer across the workflow VM boundary');
    if (t > MAX_ITEMS) throw new Error('array length ' + t + ' exceeds the maximum of ' + MAX_ITEMS + ' supported across the workflow VM boundary');
    return Array.from(a);
  };
  const dropped = (what, n) => { if (n > 0) __h.fail(what + ': ' + n + ' ' + (n === 1 ? 'slot' : 'slots') + ' dropped — token budget exceeded', false); };
  async function parallel(P) {
    const B = __h.fork('parallel');
    await null;
    if (!Array.isArray(P)) throw new TypeError('parallel() expects an array of functions');
    const J = items(P, 'parallel');
    if (J.length === 0) return [];
    __h.checkCaps();
    for (const ie of J) {
      if (typeof ie !== 'function') throw new TypeError('parallel() expects an array of functions, not promises. Wrap each call: () => agent(...)');
    }
    const Te = await Promise.allSettled(J.map((ie, qe) => {
      try { return B.inSlot(qe, () => (async () => ({ v: await ie() }))()); } catch (Ce) { return Promise.reject(Ce); }
    }));
    B.join();
    let Se = 0;
    const ce = Te.map((ie, qe) => {
      if (ie.status === 'fulfilled') return ie.value.v;
      const { name, msg } = errInfo(ie.reason);
      if (name === 'WorkflowBudgetExceededError') { Se++; return null; }
      __h.fail('parallel[' + qe + '] failed: ' + msg, true);
      return null;
    });
    dropped('parallel', Se);
    return ce;
  }
  async function pipeline(P, ...B) {
    const J = __h.fork('pipeline');
    await null;
    if (!Array.isArray(P)) throw new TypeError('pipeline() expects an array as the first argument');
    const Te = items(P, 'pipeline');
    if (Te.length === 0) return [];
    __h.checkCaps();
    for (const Ce of B) {
      if (typeof Ce !== 'function') throw new TypeError('pipeline() stages must be functions: pipeline(items, item => ..., result => ...)');
    }
    const ce = await Promise.allSettled(Te.map((Ce, Ae) => J.inSlot(Ae, async () => {
      let Me = { v: await Ce };
      for (const Xe of B) {
        if (Me.v === null) break;
        Me = { v: await Xe(Me.v, Ce, Ae) };
      }
      return Me;
    })));
    J.join();
    let ie = 0;
    const qe = ce.map((Ce, Ae) => {
      if (Ce.status === 'fulfilled') return Ce.value.v;
      const { name, msg } = errInfo(Ce.reason);
      if (name === 'WorkflowBudgetExceededError') { ie++; return null; }
      __h.fail('pipeline[' + Ae + '] failed: ' + msg, true);
      return null;
    });
    dropped('pipeline', ie);
    return qe;
  }
  const define = (o, k, v) => Object.defineProperty(o, k, { value: v, writable: true, enumerable: true, configurable: true });
  const budget = Object.freeze({ __proto__: null, total: __h.budgetTotal,
    spent: () => __h.spent(), remaining: () => (__h.budgetTotal == null ? Infinity : Math.max(0, __h.budgetTotal - __h.spent())) });
  define(globalThis, 'agent', mkAgent(undefined));
  define(globalThis, 'parallel', parallel);
  define(globalThis, 'pipeline', pipeline);
  define(globalThis, 'log', (m) => { __h.log(toStr(m)); });
  define(globalThis, 'phase', (t) => { __h.phase(toStr(t)); });
  define(globalThis, 'console', mkConsole((m) => __h.log(m)));
  define(globalThis, 'budget', budget);
  define(globalThis, 'setTimeout', (fn, ms) => __h.setTimeout(fn, typeof ms === 'number' ? ms : typeof ms === 'string' ? (+ms || 0) : 0));
  define(globalThis, 'clearTimeout', (id) => __h.clearTimeout(id));
  define(globalThis, 'args', __h.args === undefined ? undefined : JSON.parse(__h.args));
  // A child workflow (workflow()) runs with its own agent, whose calls
  // are grouped under the child's phase, and its own log prefix.
  define(globalThis, 'workflow', async (nameOrRef, a) => {
    const c = await __h.loadChild(nameOrRef);
    const group = __h.reservePhase(c.name);
    __h.log('▸ running dynamic workflow ' + c.name);
    const pre = '[' + c.name + '] ';
    const childLog = (m) => __h.log(pre + m);
    const nested = () => Promise.reject(new Error('workflow() cannot be called from within a child workflow — nesting is limited to one level. Inline the inner script or call its agents directly.'));
    try {
      const v = await c.fn(mkAgent(group), parallel, pipeline, nested, a === undefined ? undefined : JSON.parse(JSON.stringify(a)),
        () => {}, (m) => childLog(toStr(m)), mkConsole(childLog));
      __h.log('▸ ' + c.name + ' done');
      return v === undefined ? undefined : JSON.parse(JSON.stringify(v) ?? 'null');
    } catch (err) {
      const { name, msg } = errInfo(err);
      const shown = name + ': ' + msg;
      __h.fail(group + ': ' + shown, false);
      __h.log('▸ ' + c.name + ' failed: ' + shown);
      const e2 = new Error(msg); e2.name = name;
      throw e2;
    }
  });
})`

// wrapBody turns a script body into the expression the realm runs: an
// async function called at once (top-level await and return work).
func wrapBody(body string) string {
	return "[(async () => {'use strict';\n" + body + "\n})(), " + yieldedHook + "()][0]"
}

// yieldedHook is called once the script's first synchronous stretch has
// returned to the host: a watchdog that fires after it interrupts a
// script that keeps queueing promise jobs.
const yieldedHook = "__sxhWorkflowYielded"

// wrapChild turns a child workflow's body into a function of its realm
// bindings.
func wrapChild(body string) string {
	return "(async (agent, parallel, pipeline, workflow, args, phase, log, console) => {'use strict';\n" + body + "\n})"
}
