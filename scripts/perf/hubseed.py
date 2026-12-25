#!/usr/bin/env python3
"""hubseed: fill an sxh-daemon database with stored sessions, for timing the
agents view on a large, old database (docs/perf/results/hub-open.md).

    scripts/perf/hubseed.py <dir> <n>

<dir>/data/sxh.db is the database of a stopped, isolated daemon (its own data
directory, never the user's) that holds one session named "template" with two
finished turns (fake provider). The template is cloned into n primary sessions
with their turns, items, events, sequences and jobs/<id>/state.json: 10 %
archived, 20 % with two finished subagent children, 5 % with 200 turns, the
rest with 1 to 5 turns; ages spread over 60 days."""
import sqlite3, sys, os, json, random, secrets, time
D, N = sys.argv[1], int(sys.argv[2])
random.seed(N)
db = sqlite3.connect(os.path.join(D, "data", "sxh.db"))
db.execute("pragma journal_mode=wal")
tsid = db.execute("select id from sessions where name='template'").fetchone()[0]
cols = lambda t: [r[1] for r in db.execute("pragma table_info(%s)" % t)]
trow = dict(zip(cols("sessions"), db.execute("select * from sessions where id=?", (tsid,)).fetchone()))
tturns = [dict(zip(cols("turns"), r)) for r in db.execute("select * from turns where session_id=? order by created_at", (tsid,))]
titems = [dict(zip(cols("conversation_items"), r)) for r in db.execute("select * from conversation_items where session_id=? order by seq", (tsid,))]
tevents = [dict(zip(cols("events"), r)) for r in db.execute("select * from events where session_id=? order by sequence", (tsid,))]
tstate = json.load(open(os.path.join(D, "data", "jobs", tsid[4:12], "state.json")))
turn0 = tturns[-1]  # the plain later turn (no first-turn context items)
items0 = [i for i in titems if i["turn_id"] == turn0["id"]]
events0 = [e for e in tevents if turn0["id"] in e["payload"]]
rid = lambda p: p + "_" + secrets.token_hex(12)
ins = lambda t, d: db.execute("insert into %s (%s) values (%s)" % (t, ",".join(d), ",".join("?" * len(d))), list(d.values()))
now = time.time_ns()
WORDS = "fix build flaky test storage refactor parser add retry logic review docs migrate schema profile startup bump deps investigate crash".split()
def mk(kind="primary", parent="", status="IDLE", turns=1, age_ns=0, name=None):
    sid = rid("ses"); base = now - age_ns
    s = dict(trow); s.update(id=sid, name=name if name is not None else " ".join(random.sample(WORDS, 3)), status=status, kind=kind,
                             parent_session_id=parent, created_at=base, updated_at=base + turns * 10**9, current_turn_id="")
    ins("sessions", s)
    seq = evs = 0
    last = ""
    for k in range(turns):
        tid = rid("trn"); t0 = base + k * 10**9
        prompt = "%s number %d: %s" % (" ".join(random.sample(WORDS, 5)), k, "details " * random.randint(1, 40))
        t = dict(turn0); t.update(id=tid, session_id=sid, input=prompt, result="(fake) " + prompt, execution_id=tid,
                                  started_at=t0, completed_at=t0 + 5 * 10**8, created_at=t0, updated_at=t0 + 5 * 10**8)
        ins("turns", t)
        for it in items0:
            seq += 1
            i = dict(it); c = it["content"]
            if it["type"] == "user_message": c = json.dumps({"text": prompt})
            elif it["type"] == "assistant_message":
                try:
                    cj = json.loads(c); cj["text"] = "(fake) " + prompt + (" long answer text" * random.randint(1, 200)); c = json.dumps(cj)
                except Exception: pass
            i.update(id=rid("itm"), session_id=sid, turn_id=tid, seq=seq, created_at=t0 + seq, content=c)
            ins("conversation_items", i)
        for ev in events0:
            evs += 1
            e = dict(ev); e.update(id=rid("evt"), session_id=sid, sequence=evs, occurred_at=t0 + evs,
                                   payload=ev["payload"].replace(turn0["id"], tid).replace(tsid, sid))
            ins("events", e)
        last = prompt
    ins("sequences", {"scope": "evt:" + sid, "last": evs}); ins("sequences", {"scope": "itm:" + sid, "last": seq})
    if kind == "primary":
        jd = os.path.join(D, "data", "jobs", sid[4:12]); os.makedirs(jd, exist_ok=True)
        st = dict(tstate); st.update(sessionId=sid, resumeSessionId=sid, daemonShort=sid[4:12], name=s["name"], intent=last,
                                     detail="(fake) " + last[:200], output={"result": "(fake) " + last[:300]})
        json.dump(st, open(os.path.join(jd, "state.json"), "w"))
    return sid, tid
DAY = 86400 * 10**9
for n in range(N):
    r = n % 20
    age = random.randint(0, 60 * DAY) + 3600 * 10**9
    if r in (0, 1):
        mk(status="ARCHIVED", turns=random.randint(1, 5), age_ns=age)
    elif r == 2:
        mk(turns=200, age_ns=age)
    elif r in (3, 4, 5, 6):
        sid, tid = mk(turns=random.randint(1, 5), age_ns=age)
        for c in range(2):
            cid, ctid = mk(kind="subagent", parent=sid, turns=random.randint(1, 3), age_ns=age, name="sub %d" % c)
            db.execute("update sessions set parent_turn_id=?, parent_call_id=? where id=?", (tid, "call_%d" % c, cid))
            ins("subagent_runs", dict(child_session_id=cid, parent_session_id=sid, parent_turn_id=tid, parent_call_id="call_%d_%s" % (c, cid),
                child_turn_id=ctid, description="look into part %d" % c, subagent_type="general-purpose", model="", background=c,
                status="completed", result_preview="done", error="", stopped_by="", runs=1, started_at=now - age, completed_at=now - age + 10**9))
    else:
        mk(turns=random.randint(1, 5), age_ns=age)
db.commit()
print("sessions", db.execute("select count(*) from sessions").fetchone()[0], "turns", db.execute("select count(*) from turns").fetchone()[0],
      "items", db.execute("select count(*) from conversation_items").fetchone()[0], "events", db.execute("select count(*) from events").fetchone()[0])
db.execute("pragma wal_checkpoint(truncate)"); db.close()
