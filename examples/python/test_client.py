#!/usr/bin/env python3
from __future__ import annotations

import io
import json
from pathlib import Path
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, str(Path(__file__).resolve().parent))
import client  # noqa: E402


class FakeAPI:
    def __init__(self, steps):
        self.steps = list(steps)
        self.requests = []
        api = self

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                api.requests.append(self.path)
                step = api.steps.pop(0) if len(api.steps) > 1 else api.steps[0]
                status, body, ctype = step(self.path) if callable(step) else step
                payload = body if isinstance(body, bytes) else json.dumps(body).encode("utf-8")
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(payload)))
                self.end_headers()
                self.wfile.write(payload)

            def log_message(self, format, *args):
                pass

        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)

    @property
    def url(self):
        return f"http://127.0.0.1:{self.server.server_address[1]}"

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *exc):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)


def snap_step(stale, snap_id=1, main=None):
    body = {
        "snapshotId": snap_id,
        "build": 95041,
        "stale": stale,
        "mainPlayer": main,
        "units": [{"unitType": 0, "unitId": 99, "name": "InactiveHero"}],
        "warnings": [],
    }
    return 200, body, "application/json"


UNAVAIL = (
    503,
    {"error": {"code": "snapshot_unavailable", "message": "no snapshot available yet"}},
    "application/json",
)


class ClientTests(unittest.TestCase):
    def test_503_raises_typed_unavailable_and_stale_preserved(self):
        with FakeAPI([UNAVAIL]) as api:
            with self.assertRaises(client.SnapshotUnavailable) as cm:
                client.get_snapshot(api.url)
            self.assertEqual(cm.exception.status, 503)
        with FakeAPI([snap_step(True, 7, {"name": "Hero", "level": 10})]) as api:
            s = client.get_snapshot(api.url, types="0,1", limit=10)
            self.assertTrue(s["stale"])
            player = client.main_player_from_snapshot(s)
            self.assertIsNotNone(player)
            assert player is not None
            self.assertEqual(player["name"], "Hero")
            self.assertIn("types=0%2C1", api.requests[0].replace("types=0,1", "types=0%2C1"))

    def test_main_player_never_guesses_from_units(self):
        s = {"mainPlayer": None, "units": [{"unitType": 0, "name": "Hero"}]}
        self.assertIsNone(client.main_player_from_snapshot(s))

    def test_wait_for_fresh_polls_past_503_and_stale(self):
        steps = [UNAVAIL, snap_step(True, 1), snap_step(False, 2, {"name": "Hero"})]
        with FakeAPI(steps) as api:
            fresh = client.wait_for_fresh_snapshot(api.url, timeout=5, poll_interval=0.01)
            self.assertEqual(fresh["snapshotId"], 2)
            self.assertFalse(fresh["stale"])

    def test_loopback_only_base_url(self):
        with self.assertRaises(ValueError):
            client.validate_base_url("http://example.com")
        with self.assertRaises(ValueError):
            client.validate_base_url("http://127.0.0.1:8765/")

    def test_sse_parser_multiline_crlf_comments_and_limits(self):
        raw = (
            b": keepalive\r\n"
            b"event: snapshot\r\nid: 42\r\ndata: {\"a\":\r\ndata: 1}\r\n\r\n"
            b"event: ignored-no-data\n\n"
            b"data: plain-text\n\n"
        )
        events = list(client.iter_sse(io.BytesIO(raw)))
        self.assertEqual(len(events), 2)
        self.assertEqual(events[0]["event"], "snapshot")
        self.assertEqual(events[0]["id"], "42")
        self.assertEqual(events[0]["data"], '{"a":\n1}')
        self.assertEqual(json.loads(events[0]["data"]), {"a": 1})
        self.assertEqual(events[1]["event"], "message")
        self.assertEqual(events[1]["data"], "plain-text")

        with self.assertRaises(ValueError):
            list(client.iter_sse(io.BytesIO(b"data: " + b"x" * 200 + b"\n\n"), max_line_bytes=64))

    def test_synthesized_sse_over_snapshot_polling(self):
        steps = [UNAVAIL, snap_step(True, 1), snap_step(False, 2, {"name": "Hero"})]
        with FakeAPI(steps) as api:
            out = io.StringIO()
            events = client.stream_snapshots_sse(
                api.url, emit=lambda text: (out.write(text), None)[1], count=3, interval=0.01
            )
            self.assertEqual(events, 3)
        text = out.getvalue()
        self.assertIn("event: unavailable", text)
        self.assertIn("event: stale", text)
        self.assertIn("event: snapshot", text)
        # Verify synthesized SSE stream round-trips through our own SSE parser.
        parsed = list(client.iter_sse(io.BytesIO(text.encode("utf-8"))))
        self.assertEqual([e["event"] for e in parsed], ["unavailable", "stale", "snapshot"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
