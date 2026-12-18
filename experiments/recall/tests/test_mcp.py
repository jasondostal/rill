import asyncio
import sys
import tempfile
import unittest
from contextlib import asynccontextmanager
from pathlib import Path

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

from evidence.store import Store


@asynccontextmanager
async def connection(path, *args):
    params = StdioServerParameters(
        command=sys.executable,
        cwd=Path(__file__).resolve().parents[1],
        args=["-B", "-m", "evidence", "--db", str(path), "serve", *args],
        env={"OPENBLAS_NUM_THREADS": "1", "PYTHONDONTWRITEBYTECODE": "1"},
    )
    async with stdio_client(params) as (rx, tx), ClientSession(rx, tx) as client:
        await client.initialize()
        yield client


async def exercise(t, path):
    async with connection(path) as reader, connection(path, "--scratch") as writer:
        read = {s.name for s in (await reader.list_tools()).tools}
        write = {s.name: s for s in (await writer.list_tools()).tools}
        t.assertEqual(read, {"recall", "source", "orient"})
        t.assertEqual(set(write), read | {"remember"})
        t.assertEqual(set(write["remember"].inputSchema["properties"]), {"memory"})
        t.assertEqual(write["remember"].inputSchema["required"], ["memory"])

        async def call(session, name, **kwargs):
            result = await session.call_tool(name, kwargs)
            t.assertFalse(result.isError)
            return result.structuredContent

        t.assertFalse(write["remember"].inputSchema["additionalProperties"])
        invalid = await writer.call_tool(
            "remember", {"memory": "This must not be saved.", "tags": ["wrong"]}
        )
        t.assertTrue(invalid.isError)
        t.assertTrue(
            (
                await reader.call_tool(
                    "orient", {"task": "Lake", "projects": ["wrong"]}
                )
            ).isError
        )
        t.assertTrue(
            (await writer.call_tool("remember", {"memory": {"body": "no"}})).isError
        )
        t.assertTrue((await writer.call_tool("remember", {"memory": "   "})).isError)

        raw = "  Prefer Lake's classic style, except on the night map.  "
        t.assertFalse((await call(reader, "orient", task="Lake style"))["sources"])
        ans = await call(writer, "remember", memory=raw)
        t.assertEqual(ans["id"], 1)
        t.assertEqual((await call(reader, "source", note_id=ans["id"]))["body"], raw)
        t.assertEqual(
            (await call(reader, "orient", task="Lake style"))["sources"][0]["excerpt"],
            raw,
        )
        await call(
            writer, "remember", memory="Correction. The Lake night map should be amber."
        )
        result = await call(
            reader, "recall", query="What style for the Lake night map?"
        )
        t.assertEqual(len(result["sources"]), 2)
        exact = await call(reader, "recall", query="amber", strategy="text")
        t.assertEqual([r["id"] for r in exact["sources"]], [2])
        quote = await call(reader, "recall", query="LAKE's classic", strategy="literal")
        t.assertEqual([r["excerpt"] for r in quote["sources"]], [raw])
        trace = await call(reader, "recall", query="amber", strategy="changes")
        t.assertEqual(trace["sources"], exact["sources"])
        detail = await call(reader, "recall", query="amber", strategy="detail")
        t.assertEqual(detail["sources"][0]["start"], 0)
        t.assertFalse(detail["sources"][0]["clipped_after"])
        t.assertIn("amber", result["sources"][-1]["excerpt"])


class ProtocolTests(unittest.TestCase):
    def test_two_agents_over_stdio(self):
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "lab.db"
            Store(path, create=True).close()
            asyncio.run(asyncio.wait_for(exercise(self, path), timeout=40))
