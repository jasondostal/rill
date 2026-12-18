"""One OpenRouter call for a reviewed Rill test packet on stdin. Prints a draft."""

import argparse
from hashlib import sha256
from http.client import HTTPException, HTTPSConnection
import json
import os
import sys

from dream_evidence import PROMPT, restore_citations, task


MODEL = "deepseek/deepseek-v4.1-flash-1214"
PROVIDER = "deepinfra/fp8"
# The endpoint counts reasoning and structured output against the same cap.
# Leave room for histories containing several independent changes.
DREAM_TOKENS = 8192


def request_body(packet, model, provider):
    evidence, schema = task(packet)
    return completion_body(PROMPT, evidence, "dream", schema, model, provider, DREAM_TOKENS)


def completion_body(prompt, evidence, name, schema, model=MODEL, provider=PROVIDER, max_tokens=4096):
    return {
        "model": model, "max_tokens": max_tokens,
        "provider": {"only": [provider], "allow_fallbacks": False,
                     "require_parameters": True, "data_collection": "deny", "zdr": True},
        "messages": [{"role": "system", "content": prompt},
                     {"role": "user", "content": json.dumps(evidence, ensure_ascii=False)}],
        "response_format": {"type": "json_schema", "json_schema": {
            "name": name, "strict": True, "schema": schema,
        }},
    }


def complete(body, key):
    conn = HTTPSConnection("openrouter.ai", timeout=165)
    try:
        conn.request("POST", "/api/v1/chat/completions", json.dumps(body),
                     {"Authorization": "Bearer " + key, "Content-Type": "application/json"})
        response = conn.getresponse()
        if response.status != 200:
            # Provider errors can contain the supplied notes.
            raise ValueError(f"OpenRouter HTTP {response.status} (no fallback)")
        return json.load(response)
    finally:
        conn.close()


def response_json(result):
    choice = result["choices"][0]
    if choice["finish_reason"] == "length":
        raise ValueError("incomplete response: token limit reached, draft discarded")
    if choice["finish_reason"] != "stop":
        raise ValueError("incomplete response: draft discarded")
    return json.loads(choice["message"]["content"])


def draft(packet, body, result):
    # Model-authored text never supplies the routing or billing metadata.
    findings = response_json(result)["findings"]
    restore_citations(packet, findings)
    usage = result["usage"]
    settings = {
        "agent": "discovery-v2", "provider": result["provider"],
        "prompt_sha256": sha256(body["messages"][0]["content"].encode()).hexdigest(),
        "requested_model": body["model"], "routing": body["provider"],
        "max_tokens": body["max_tokens"], "prompt_tokens": usage["prompt_tokens"],
        "completion_tokens": usage["completion_tokens"],
    }
    return {"model": result["model"], "settings": json.dumps(settings),
            "cost_usd": usage["cost"], "findings": findings}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--model", default=MODEL)
    parser.add_argument("--provider", default=PROVIDER)
    args = parser.parse_args()
    key = os.getenv("OPENROUTER_API_KEY")
    if not key:
        sys.exit("Set OPENROUTER_API_KEY to run the OpenRouter trial.")
    try:
        packet = json.load(sys.stdin)
        body = request_body(packet, args.model, args.provider)
        result = complete(body, key)
        output = draft(packet, body, result)
    except (OSError, HTTPException):
        sys.exit("OpenRouter connection failed. No automatic retry.")
    except (KeyError, IndexError, TypeError, json.JSONDecodeError):
        sys.exit("Invalid dream packet, OpenRouter response or citation.")
    except ValueError as error:
        sys.exit(str(error))
    print(json.dumps(output))


if __name__ == "__main__":
    main()
