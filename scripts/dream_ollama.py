"""Draft a Rill dream using installed weights on a local Ollama server."""

import argparse
from hashlib import sha256
from http.client import HTTPConnection, HTTPException
import json
import sys

from dream_evidence import PROMPT, restore_citations, task


def request_body(packet, model, context, limit, seed):
    evidence, schema = task(packet)
    if not 0 < limit < context:
        raise ValueError("invalid completion or context size")
    return {
        "model": model, "format": schema, "stream": False,
        "messages": [{"role": "system", "content": PROMPT},
                     {"role": "user", "content": json.dumps(evidence, ensure_ascii=False)}],
        "options": {"num_ctx": context, "num_predict": limit, "temperature": 0, "seed": seed},
    }


def post(port, path, payload):
    # A literal loopback host and a direct connection avoid environment
    # proxies. Never follow redirects or forward upstream response bodies.
    conn = HTTPConnection("127.0.0.1", port, timeout=900)
    try:
        conn.request("POST", path, json.dumps(payload), {"Content-Type": "application/json"})
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError(f"Ollama HTTP {response.status} during {path}")
        return json.load(response)
    finally:
        conn.close()


def complete(body, port):
    # Check the installed model before handing any notes to the server.
    info = post(port, "/api/show", {"model": body["model"]})
    if (info.get("remote_model") or info.get("remote_host") or
            not info.get("tensors") or info.get("details", {}).get("format") != "gguf"):
        raise ValueError("expected local GGUF weights, no notes sent")
    return post(port, "/api/chat", body)


def draft(packet, body, result):
    if not result.get("done") or result.get("done_reason") != "stop":
        raise ValueError("incomplete response, draft discarded")
    options = body["options"]
    prompt, completion = result["prompt_eval_count"], result["eval_count"]
    if prompt + completion >= options["num_ctx"]:
        raise ValueError("context exhausted, increase --context or narrow the replay")
    findings = json.loads(result["message"]["content"])["findings"]
    settings = {
        "agent": "discovery-v2", "provider": "ollama",
        "prompt_sha256": sha256(PROMPT.encode()).hexdigest(),
        "options": options, "prompt_tokens": prompt, "completion_tokens": completion,
    }
    return {"model": body["model"], "settings": json.dumps(settings), "seed": options["seed"],
            "findings": restore_citations(packet, findings)}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--model", required=True, help="Installed local GGUF model name")
    parser.add_argument("--port", type=int, default=11434, help="Local Ollama port")
    parser.add_argument("--context", type=int, default=8192)
    parser.add_argument("--max-tokens", type=int, default=2000)
    parser.add_argument("--seed", type=int, default=42)
    args = parser.parse_args()
    try:
        packet = json.load(sys.stdin)
        body = request_body(packet, args.model, args.context, args.max_tokens, args.seed)
        output = draft(packet, body, complete(body, args.port))
    except (OSError, HTTPException):
        sys.exit("Local Ollama connection failed. No automatic retry.")
    except (KeyError, IndexError, TypeError, json.JSONDecodeError):
        sys.exit("Invalid dream packet, model response or citation.")
    except ValueError as error:
        sys.exit(str(error))
    print(json.dumps(output))


if __name__ == "__main__":
    main()
