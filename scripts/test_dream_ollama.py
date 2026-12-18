"""Offline checks for the local discovery agent. No running server needed."""

import json
import unittest
from unittest.mock import patch

import dream_ollama as agent
import dream_openrouter


class LocalDreamTest(unittest.TestCase):
    def setUp(self):
        self.packet = {
            "sections": ["preferences"],
            "notes": [
                {"id": "memory:one", "memory": "First.", "author": "private-author"},
                {"id": "memory:two", "memory": "Second.", "origin": "private-key"},
            ],
        }
        self.body = agent.request_body(self.packet, "local-model", 4096, 1000, 42)
        self.response = {
            "done": True, "done_reason": "stop", "prompt_eval_count": 200, "eval_count": 50,
            "message": {"content": json.dumps({"model": "false", "findings": [
                {"section": "preferences", "kind": "change", "text": "Updated.",
                 "scope": "Trial", "sources": ["n2"], "earlier": ["n1"],
                 "exceptions": [], "contrary": []}]})},
        }

    def test_shared_contract(self):
        remote = dream_openrouter.request_body(self.packet, "test", "test")
        self.assertEqual(self.body["messages"], remote["messages"])
        self.assertEqual(self.body["format"], remote["response_format"]["json_schema"]["schema"])
        self.assertNotIn("memory:one", json.dumps(self.body))
        self.assertNotIn("private-", json.dumps(self.body))
        with self.assertRaises(ValueError):
            agent.request_body(self.packet, "test", 1000, 2000, 42)

    @patch("dream_ollama.post")
    def test_preflight_before_sending_text(self, post):
        gguf = {"tensors": [{"name": "weight"}], "details": {"format": "gguf"}}
        for info in ({}, gguf | {"remote_model": "model"}, gguf | {"remote_host": "example"}):
            post.reset_mock()
            post.return_value = info
            with self.assertRaises(ValueError):
                agent.complete(self.body, 12345)
            post.assert_called_once_with(12345, "/api/show", {"model": "local-model"})
        post.side_effect = [gguf, self.response]
        self.assertEqual(agent.complete(self.body, 12345), self.response)
        post.assert_called_with(12345, "/api/chat", self.body)

    def test_draft_and_context(self):
        out = agent.draft(self.packet, self.body, self.response)
        self.assertEqual(out["model"], "local-model")
        self.assertEqual(out["seed"], 42)
        self.assertEqual(json.loads(out["settings"])["provider"], "ollama")
        self.assertEqual(out["findings"][0]["earlier"], ["memory:one"])
        self.assertEqual(out["findings"][0]["sources"], ["memory:two"])
        for bad in ({"done": False}, {"done_reason": "length"}, {"prompt_eval_count": 4090}):
            with self.assertRaises(ValueError):
                agent.draft(self.packet, self.body, self.response | bad)


if __name__ == "__main__":
    unittest.main()
