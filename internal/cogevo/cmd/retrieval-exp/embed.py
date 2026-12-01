#!/usr/bin/env python3
"""Embedding baseline for EXP-001 (docs/cognitive-evolution/experiments/EXP-001-session-log-retrieval.md).

Reads units.jsonl and queries.jsonl written by `retrieval-exp -export-embed DIR`, embeds them with a
local ONNX model through fastembed (no network model calls once the model is cached), and writes
little-endian float32 vectors the Go program searches:

  chunks.f32      one vector per chunk, dim floats each
  chunk_unit.i32  the unit index of each chunk
  queries.f32     one vector per query, in file order
  meta.json       model, dim, counts and chunking bounds

A unit longer than CHUNK_CHARS is cut into windows of CHUNK_CHARS with STRIDE overlap, at most
MAX_CHUNKS windows (the head of a long tool result); the model's own 128-token limit would otherwise
silently truncate it. The bound is reported as a limit of the baseline.
"""
import json
import os
import sys
import time

import numpy as np
from fastembed import TextEmbedding

MODEL = os.environ.get("EXP_EMBED_MODEL", "sentence-transformers/paraphrase-multilingual-MiniLM-L12-v2")
CACHE = os.environ.get("EXP_EMBED_CACHE", "/tmp/lc-cogevo-models")
CHUNK_CHARS = 400
STRIDE = 320
MAX_CHUNKS = 8


def read(path):
    with open(path, encoding="utf-8") as f:
        return [json.loads(line)["text"] for line in f]


def chunks(text):
    if len(text) <= CHUNK_CHARS:
        return [text]
    out = []
    for start in range(0, len(text), STRIDE):
        out.append(text[start:start + CHUNK_CHARS])
        if len(out) == MAX_CHUNKS or start + CHUNK_CHARS >= len(text):
            break
    return out


def main(d):
    units = read(os.path.join(d, "units.jsonl"))
    queries = read(os.path.join(d, "queries.jsonl"))
    texts, owner = [], []
    for i, u in enumerate(units):
        for c in chunks(u):
            texts.append(c)
            owner.append(i)
    model = TextEmbedding(MODEL, cache_dir=CACHE, local_files_only=True)
    t0 = time.time()
    cv = np.array(list(model.embed(texts, batch_size=64)), dtype="<f4")
    t1 = time.time()
    qv = np.array(list(model.embed(queries, batch_size=64)), dtype="<f4")
    t2 = time.time()
    cv.tofile(os.path.join(d, "chunks.f32"))
    np.array(owner, dtype="<i4").tofile(os.path.join(d, "chunk_unit.i32"))
    qv.tofile(os.path.join(d, "queries.f32"))
    meta = {
        "model": MODEL,
        "dim": int(cv.shape[1]),
        "chunks": len(texts),
        "units": len(units),
        "queries": len(queries),
        "chunk_chars": CHUNK_CHARS,
        "stride": STRIDE,
        "max_chunks": MAX_CHUNKS,
        "embed_seconds_chunks": round(t1 - t0, 2),
        "embed_seconds_queries": round(t2 - t1, 3),
        "fastembed": __import__("fastembed").__version__,
    }
    with open(os.path.join(d, "meta.json"), "w") as f:
        json.dump(meta, f, indent=2)
    print(json.dumps(meta))


if __name__ == "__main__":
    main(sys.argv[1])
