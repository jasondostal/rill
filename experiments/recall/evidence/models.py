"""CPU inference from explicitly supplied local models only."""

import hashlib
from pathlib import Path

import numpy as np


class MiniLM:
    def __init__(self, model_dir: Path, threads=2):
        import onnxruntime as ort
        from tokenizers import Tokenizer

        self.sessions, self.tokenizers = {}, {}
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        # A single long question otherwise reserves the largest batch's
        # buffers for the lifetime of every local agent's MCP server.
        opts.enable_cpu_mem_arena = False
        opts.add_session_config_entry("session.intra_op.allow_spinning", "0")
        fingerprint = hashlib.sha256(b"single-text-embedding-v1\0")
        for mode, limit in [("embed", 256), ("rank", 320)]:
            graph = model_dir / (mode + ".onnx")
            vocab = model_dir / (mode + ".json")
            for path in (graph, vocab):
                with path.open("rb") as src:
                    fingerprint.update(hashlib.file_digest(src, "sha256").digest())
            self.sessions[mode] = ort.InferenceSession(
                str(graph), opts, providers=["CPUExecutionProvider"]
            )
            tokens = Tokenizer.from_file(str(vocab))
            tokens.enable_truncation(max_length=limit)
            tokens.enable_padding()
            self.tokenizers[mode] = tokens
        self.fingerprint = fingerprint.hexdigest()

    def _run(self, mode, items):
        encoded = self.tokenizers[mode].encode_batch(items)
        feat = {
            key: np.asarray([getattr(x, attr) for x in encoded], dtype=np.int64)
            for key, attr in [
                ("ids", "ids"),
                ("types", "type_ids"),
                ("mask", "attention_mask"),
            ]
        }
        return self.sessions[mode].run(None, feat)[0]

    def encode(self, texts):
        # Dynamic int8 scales depend on the entire input tensor. A note
        # must embed the same way during a rebuild and a one-note append,
        # even when other notes in the collection have changed.
        if not texts:
            return np.empty((0, 384), dtype=np.float32)
        return np.concatenate([self._run("embed", [s]) for s in texts])

    def rerank(self, query, texts, batch=8):
        pairs = [(query, text) for text in texts]
        if not pairs:
            return np.empty((0,), dtype=np.float32)
        return np.concatenate(
            [
                self._run("rank", pairs[j : j + batch])
                for j in range(0, len(texts), batch)
            ]
        )
