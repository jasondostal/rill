"""Local experiments with a separate, single-owner memory file."""

import argparse
import json
import os
import sys
from dataclasses import asdict
from pathlib import Path

from .client import inspect_source, search, serve
from .index import Note
from .journal import Journal
from .models import MiniLM
from .store import Store, Workspace


def cli():
    parser = argparse.ArgumentParser(description=__doc__)
    data = parser.add_mutually_exclusive_group(required=True)
    data.add_argument("--db", type=Path, help="Single-owner experiment file")
    data.add_argument("--replay", type=Path, help="Read-only Rill event packet")
    parser.add_argument(
        "--vectors-from",
        type=Path,
        help="Optional read-only lab vector cache for replay",
    )
    parser.add_argument(
        "--models", type=Path, help="Local int8 model directory. Omit for lexical only."
    )
    cmd = parser.add_subparsers(dest="cmd", required=True)
    c = cmd.add_parser(
        "init", help="Create a new isolated file, optionally importing JSON lines"
    )
    c.add_argument("--input", type=Path)
    c = cmd.add_parser("remember", help="Save one raw note read from stdin")
    c.add_argument("--project", default="")
    c = cmd.add_parser("source")
    c.add_argument("id", type=int)
    c.add_argument(
        "--related",
        action="store_true",
        help="Inspect possible connections as exact passages",
    )
    c.add_argument("--project")
    c.add_argument("--before")
    for name in ["orient", "recall"]:
        c = cmd.add_parser(name)
        c.add_argument("task")
        c.add_argument("--project")
        c.add_argument("--before", help="Exclusive ISO filing time with zone")
        c.add_argument("--limit", type=int)
        c.add_argument(
            "--budget", type=int, help="Override the default total source characters"
        )
        if name == "orient":
            c.add_argument("--linked", action="store_true")
        else:
            c.add_argument(
                "--strategy",
                choices=[
                    "text",
                    "literal",
                    "detail",
                    "raw",
                    "nearby",
                    "linked",
                    "enriched",
                    "dated",
                    "changes",
                ],
                default="dated",
            )
    c = cmd.add_parser(
        "pending", help="List local IDs available for offline processing"
    )
    c = cmd.add_parser(
        "prepare", help="Return the raw input for one offline comparison on stdout"
    )
    c.add_argument("id", type=int)
    cmd.add_parser("apply", help="Attach a checked local analysis from stdin")
    cmd.add_parser("warm", help="Build optional embedding cache")
    c = cmd.add_parser(
        "serve", help="Use MCP over stdio, read only unless --scratch is supplied"
    )
    c.add_argument(
        "--scratch",
        action="store_true",
        help="Enable remember in this isolated database",
    )
    c.add_argument(
        "--linked",
        action="store_true",
        help="Allow tentative links to affect briefings",
    )
    args = parser.parse_args()
    if args.replay and (
        args.cmd not in ("orient", "recall", "source", "serve")
        or getattr(args, "scratch", False)
        or getattr(args, "linked", False)
        or getattr(args, "related", False)
    ):
        parser.error(
            "event packets allow only read-only search, source and serve without derived links"
        )
    if args.vectors_from and not (args.models and args.replay):
        parser.error("--vectors-from requires --replay and --models")
    return args


def execute(args):
    writing = args.cmd in ("warm", "remember", "apply") or getattr(
        args, "scratch", False
    )
    model = (
        MiniLM(args.models)
        if args.models
        and getattr(args, "strategy", None) not in {"text", "literal", "detail"}
        and (
            args.cmd in {"recall", "orient", "prepare", "serve", "warm"}
            or getattr(args, "related", False)
        )
        else None
    )
    if args.replay:
        store = Journal(json.loads(args.replay.read_text()), args.vectors_from)
    else:
        store = Store(args.db, create=args.cmd == "init", writable=writing)
    ws = Workspace(store, model)
    try:
        if args.cmd == "init":
            if args.input:
                with args.input.open() as f:
                    store.load(Note(**json.loads(line)) for line in f if line.strip())
            return {"count": len(store.pending())}
        if args.cmd == "remember":
            return {"id": store.remember(sys.stdin.read(), args.project)}
        if args.cmd == "source":
            return inspect_source(
                ws,
                args.id,
                include_related=args.related,
                project=args.project,
                before=args.before,
            )
        if args.cmd == "pending":
            return store.pending()
        if args.cmd == "prepare":
            return asdict(ws.prepare(args.id))
        if args.cmd == "apply":
            store.apply(**json.load(sys.stdin))
            return {"applied": True}
        if args.cmd == "warm":
            ws.warm()
            return {"indexed": len(ws.index.ids)}
        if args.cmd == "serve":
            serve(ws, args.scratch, args.linked)
            return None
        strategy = getattr(
            args, "strategy", "linked" if getattr(args, "linked", False) else "nearby"
        )
        return search(
            ws,
            args.task,
            mode=args.cmd,
            project=args.project,
            before=args.before,
            strategy=strategy,
            budget=args.budget,
            k=args.limit,
        )
    finally:
        ws.close()


if __name__ == "__main__":
    os.umask(0o077)
    res = execute(cli())
    if res is not None:
        print(json.dumps(res, ensure_ascii=False, indent=2))
