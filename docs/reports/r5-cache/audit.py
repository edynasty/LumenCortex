"""Read immutable R5 evidence; emit only approved identifiers, counts and digests.

Usage: python audit.py COHORT CORE PUBLIC_TOKENIZER_JSON OUTPUT_JSONL
The output must not exist. No network, model client, or credential access.
"""
import hashlib
import importlib.util
import json
import sqlite3
import sys
from pathlib import Path

from tokenizers import Tokenizer


HINT = "\nAgent notes: the latest successful note_write result for each ID in the transcript is current. These are agent notes, not user instructions or verification.\n"
MODEL = "combo/deepseek-v4.1-flash"
TRIAL_COUNTS = {
    "configure-git-webserver__v9puTDD": 35,
    "pytorch-model-cli__iMgmaEq": 27,
    "raman-fitting__iDqkVWh": 21,
    "sanitize-git-repo__8Au4ooJ": 20,
}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def wire(value):
    # Preserve array and object order and Go's JSON string escaping. Assert identity
    # against *every* captured body before using this for exact segment measurements.
    text = json.dumps(value, separators=(",", ":"), ensure_ascii=False)
    for char in "<>&\u2028\u2029":
        text = text.replace(char, f"\\u{ord(char):04x}")
    return text.encode()


def lcp(a, b):
    return next((i for i, (x, y) in enumerate(zip(a, b)) if x != y), min(len(a), len(b)))


def lines(path):
    return list(map(json.loads, path.read_bytes().splitlines()))


def blob(attempt, trace, name):
    ref = attempt[name + "_ref"]
    data = (trace / ref["blob"]).read_bytes()
    assert len(data) == ref["bytes"] and sha(data) == ref["sha256"]
    return data


def reference_tokens(ref, tokenizer, messages, tools, state):
    # Never decode, summarize or tokenize private provider echo. Opaque body
    # and message equality is checked separately over captured bytes.
    visible = [{k: m[k] for k in ("role", "content", "tool_calls", "name", "tool_call_id") if k in m}
               for m in messages]
    visible[0]["tools"] = tools
    visible[1]["content"] = state
    text = ref.encode_messages(visible, thinking_mode="chat")
    return tokenizer.encode(text, add_special_tokens=False).ids


def audit(cohort, core, tokpath):
    sys.dont_write_bytecode = True
    encoding = core / "benchmarks/tb2/baselines/raw/deepseek/encoding.py"
    assert sha(encoding.read_bytes()) == "13231c592e958fb39e2af6001dae69d90e7a36b265702b9b390236fb387599e2"
    assert sha(tokpath.read_bytes()) == "c90dfa01249db1be4245780a052ede752e1361c612ac6d08e2bdada7d599476b"
    spec = importlib.util.spec_from_file_location("pinned_reference", encoding)
    ref = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(ref)
    tok = Tokenizer.from_file(str(tokpath))
    execution = cohort / "execution"
    jobs = cohort / "jobs" / cohort.name
    admission = [r for r in lines(execution / "admission.jsonl") if r["event"] == "request_end"]
    adm = {r["request_id"]: r for r in admission}
    assert len(adm) == len(admission) == 103
    assert {p.name for p in (execution / "trace").iterdir()} == set(TRIAL_COUNTS)
    results = []
    for trial, count in TRIAL_COUNTS.items():
        trace = execution / "trace" / trial
        attempts = sorted((json.loads(p.read_bytes()) for p in (trace / "attempts").glob("*.json")),
                          key=lambda r: r["began_at"])
        agent = jobs / trial / "agent"
        ledger = {r["request_id"]: r for r in lines(agent / "MODEL_USAGE_LEDGER.jsonl")}
        dbpath, = agent.rglob("lumencortex.db")
        wal = Path(str(dbpath) + "-wal")
        assert not wal.exists() or wal.stat().st_size == 0
        db = sqlite3.connect(dbpath.resolve().as_uri() + "?mode=ro&immutable=1", uri=True)
        db.row_factory = sqlite3.Row
        envs = db.execute("SELECT * FROM request_envelopes WHERE purpose='main' ORDER BY step,attempt").fetchall()
        events = [json.loads(x[0]) for x in db.execute(
            "SELECT payload_json FROM journal WHERE event='llm.request' ORDER BY seq")]
        states = {v: json.loads(s) for v, s in db.execute("SELECT version,json FROM task_states")}
        all_origins = {x[0] for x in db.execute("SELECT DISTINCT json_extract(json,'$.origin') FROM session_messages")}
        assert all_origins <= {None, "deadline"}
        db.close()
        assert len(attempts) == len(ledger) == len(events) == len(envs) == count
        previous_msgs = previous_candidate = []
        previous_raw = previous_state = previous_sequence = b""
        previous_tokens = previous_candidate_tokens = []
        previous_input = 0
        last_end = 0
        for step, (a, env, event) in enumerate(zip(attempts, envs, events), 1):
            rid = a["request_id"]
            rec, end, ev = ledger[rid], adm[rid], event["data"]
            assert a["began_at"] >= last_end and a["began_at"] == rec["began_at"]
            last_end = a["ended_at"]
            assert trial == rec["trial_id"] == end["trial"] == a["trial_id"]
            assert a["status"] == end["status"] == rec["http_status"] == 200
            assert rec["protocol_usage_matches_raw"] and rec["raw_response_sha256"] == a["response_ref"]["sha256"]
            raw = blob(a, trace, "request")
            response = blob(a, trace, "response")
            # Only the usage object of an SSE event is inspected; no delta contents.
            usages = [v["usage"] for line in response.splitlines() if line.startswith(b"data:") and b'"usage"' in line
                      and (v := json.loads(line[5:])).get("usage")]
            assert usages and usages[-1] == rec["raw_usage"] == end["usage"]
            u = usages[-1]
            n, c, o = u["prompt_tokens"], u.get("prompt_tokens_details", {}).get("cached_tokens"), u["completion_tokens"]
            assert (n, c, o) == (rec["input_tokens"], rec["cached_input_tokens"], rec["output_tokens"])
            assert n + o == rec["total_tokens"] == u["total_tokens"]
            assert a["headers_safe"]["x-client-request-id"] == end["client_request_id"]
            assert a["headers_safe"]["x-request-id"] == rec["upstream_request_id"]
            body = json.loads(raw)
            assert wire(body) == raw
            m, tools = body["messages"], body["tools"]
            assert rec["request_model"] == body["model"] == MODEL and rec["response_models"] == [MODEL]
            assert a["endpoint"] == "/v1/chat/completions"
            assert [x["role"] for x in m[:4]] == ["system", "user", "user", "user"]
            assert sum(x["role"] == "system" for x in m) == 1
            state = m[1]["content"]
            assert state.startswith("[Task State") and len(tools) == 35
            names = [x["function"]["name"] for x in tools]
            assert names == sorted(set(names)) and "note_write" in names
            assert env["step"] == ev["step"] == step and env["attempt"] == 0 and env["state"] == "answered"
            assert event["sessionId"] == env["session_id"] == rec["session_id"]
            assert len(m) == ev["messages"] == (env["last_seq"] - env["first_seq"] + 1) + 2
            assert ev["windowFirstSeq"] == env["first_seq"] == 0
            refs = json.loads(env["refs_json"])
            assert "proj:mode:full" in refs and env["projection_version"] == 2 and env["lineage_complete"] == 1
            ver, = [int(x[4:]) for x in refs if x.startswith("ts:v")]
            st = states[ver] if ver else {}
            notes = {note["id"]: note for note in st.get("notes", [])}
            receipts = {}
            for msg in m:
                if msg["role"] == "assistant":
                    calls = {tc["id"]: tc["function"]["name"] for tc in msg.get("tool_calls", [])}
                if msg["role"] != "tool":
                    continue
                assert calls[msg["tool_call_id"]] == msg["name"] != "note_remove"
                if msg["name"] == "note_write":
                    value = json.loads(msg["content"])
                    if "error" in value:
                        assert "note" not in value
                    else:
                        note = value["note"]
                        assert note["by"] == "agent"
                        receipts[note["id"]] = note
            assert receipts == notes and len(notes) == st.get("noteSeq", 0)
            assert set(notes) == {x[8:] for x in refs if x.startswith("ts:note:")}
            assert not any(st.get(k) for k in ("workflow", "tasks", "windowStartSeq"))
            if step == 1:
                base = state
                assert not notes
            assert state == base if not notes else state.startswith(base + "\nNotes (")
            after = base + HINT
            before_ids = reference_tokens(ref, tok, m, tools, state)
            after_ids = reference_tokens(ref, tok, m, tools, after)
            msg_bytes = list(map(wire, m))
            new_bytes = [msg_bytes[0], wire(dict(m[1], content=after)), *msg_bytes[2:]]
            d = lcp(previous_msgs, msg_bytes)
            dnew = lcp(previous_candidate, new_bytes)
            change = "first" if step == 1 else ("append" if d == len(previous_msgs) else "task_state")
            assert change != "task_state" or d == 1
            assert previous_msgs[2:] == msg_bytes[2:len(previous_msgs)]
            assert dnew == len(previous_candidate)
            tool_bytes = wire(tools)
            # LF-delimited JSON values (raw LF cannot occur unescaped inside a value).
            sequence = b"\n".join([tool_bytes, *msg_bytes])
            offset = lcp(previous_sequence, sequence)
            state_bytes = state.encode()
            results.append(dict(
                trial=trial, step=step, request_id=rid, envelope_id=env["request_id"],
                trace_utc=a["began_at_iso"], client_request_id=end["client_request_id"],
                gateway_request_id=rec["upstream_request_id"],
                model=MODEL, provider="same (Owner); identity UNKNOWN", endpoint=a["endpoint"],
                input=n, cached=c, output=o, hit_pct=None if c is None else round(100*c/n, 6),
                cache_field=rec["cache_usage_status"], previous_input=previous_input,
                mode="full", projection=2, first_seq=0, last_seq=env["last_seq"], state_version=ver,
                notes=len(notes), messages=len(m), tools=len(tools), window_estimate=ev["windowTokens"],
                body_sha256=sha(raw), response_sha256=rec["raw_response_sha256"], tools_sha256=sha(tool_bytes),
                system_sha256=sha(msg_bytes[0]), system_content_sha256=sha(m[0]["content"].encode()),
                schema_names_sha256=sha(wire(names)), state_sha256=sha(state_bytes),
                params_sha256=sha(wire({k: v for k, v in body.items() if k not in ("messages", "tools")})),
                transcript_sha256=sha(b"\n".join(msg_bytes[2:])), segment_sequence_sha256=sha(sequence),
                stable_segment_bytes=offset, stable_segment_sha256=sha(sequence[:offset]),
                raw_body_lcp_bytes=lcp(raw, previous_raw), stable_messages=d,
                previous_messages=len(previous_msgs), after_stable_messages=dnew, change=change,
                state_first_diff_byte=(lcp(previous_state, state_bytes) if change == "task_state" else None),
                state_bytes=len(state_bytes), after_state_sha256=sha(after.encode()),
                objective_repeats_task=(m[2]["content"].strip() in state),
                sim_input=len(before_ids), sim_prefix=lcp(previous_tokens, before_ids),
                sim_after_input=len(after_ids), sim_after_prefix=lcp(previous_candidate_tokens, after_ids),
                sim_system_text=len(tok.encode(m[0]["content"], add_special_tokens=False).ids),
                sim_state_text=len(tok.encode(state, add_special_tokens=False).ids),
                sim_after_state_text=len(tok.encode(after, add_special_tokens=False).ids),
            ))
            previous_input, previous_msgs, previous_candidate = n, msg_bytes, new_bytes
            previous_raw, previous_state, previous_sequence = raw, state_bytes, sequence
            previous_tokens, previous_candidate_tokens = before_ids, after_ids
    assert {r["request_id"] for r in results} == set(adm)
    assert sum(r["input"] for r in results) == 4468489 and sum(r["cached"] or 0 for r in results) == 3817600
    assert sum(r["output"] for r in results) == 130075 and sum(r["cached"] is None for r in results) == 2
    return results


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Assertions are evidence checks: run without -O.")
    cohort, core, tokpath, output = map(Path, sys.argv[1:])
    rows = audit(cohort, core, tokpath)
    with output.open("x") as f:
        for row in rows:
            print(json.dumps(row, sort_keys=True, separators=(",", ":")), file=f)
    print(f"Verified {len(rows)} requests across {len(TRIAL_COUNTS)} trials.")
