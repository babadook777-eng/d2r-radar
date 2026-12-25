#!/usr/bin/env python3
from __future__ import annotations

import io
import json
from pathlib import Path
import sys
import threading
import urllib.error
import unittest
from unittest import mock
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
        "build": "3.4.95041",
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

    def test_userinfo_rejected_in_base_and_sse_urls(self):
        for bad in (
            "http://user:pass@127.0.0.1:8765",
            "http://user@localhost:8765",
            "http://@127.0.0.1:8765",
        ):
            with self.assertRaises(ValueError, msg=bad):
                client.validate_base_url(bad)
            with self.assertRaises(ValueError, msg=bad):
                client._validate_sse_url(bad + "/api/v1/events")
        self.assertEqual(client.validate_base_url("http://[::1]:8765"), "http://[::1]:8765")

    def test_redirects_refused_and_target_never_contacted(self):
        hits = []
        target = FakeAPI([snap_step(False, 99)])
        with target:
            class RedirectHandler(BaseHTTPRequestHandler):
                def do_GET(self):
                    hits.append(self.path)
                    self.send_response(302)
                    self.send_header("Location", target.url + "/api/v1/events")
                    self.send_header("Content-Length", "0")
                    self.end_headers()

                def log_message(self, format, *args):
                    pass

            httpd = ThreadingHTTPServer(("127.0.0.1", 0), RedirectHandler)
            t = threading.Thread(target=httpd.serve_forever, daemon=True)
            t.start()
            try:
                base = f"http://127.0.0.1:{httpd.server_address[1]}"
                with self.assertRaises(client.ApiError):
                    client.get_snapshot(base)
                with self.assertRaises(client.ApiError):
                    list(client.consume_sse(base + "/api/v1/events", timeout=2))
                with self.assertRaises(client.ApiError):
                    list(client.stream_native_sse(base, max_reconnects=0))
            finally:
                httpd.shutdown()
                httpd.server_close()
                t.join(timeout=5)
        self.assertGreater(len(hits), 0)
        self.assertEqual(target.requests, [])

    def test_sse_media_type_parsed_not_prefix_matched(self):
        for ctype in ("text/event-streaming", "text/event-stream2; charset=utf-8", "application/octet-stream"):
            body = b"event: snapshot\ndata: {\"stale\":false}\n\n"
            with FakeAPI([(200, body, ctype)]) as api:
                with self.assertRaises(client.ApiError, msg=ctype):
                    list(client.consume_sse(api.url + "/api/v1/events", timeout=2))
                with self.assertRaises(client.ApiError, msg=ctype):
                    list(client.stream_native_sse(api.url, max_events=1, max_reconnects=0, sleep=lambda _s: None))
        with FakeAPI([(200, b"data: ok\n\n", "Text/Event-Stream; charset=utf-8")]) as api:
            events = list(client.stream_native_sse(api.url, max_events=1, max_reconnects=0))
            self.assertEqual(events[0]["data"], "ok")

    def test_reconnect_backoff_exponent_is_capped(self):
        delays = []
        with mock.patch.object(
            client.urllib.request.OpenerDirector, "open", side_effect=urllib.error.URLError("offline")
        ):
            with self.assertRaises(client.ApiError):
                list(client.stream_native_sse(
                    max_reconnects=1100, reconnect_delay=0.01, max_reconnect_delay=0.05,
                    sleep=delays.append,
                ))
        self.assertEqual(len(delays), 1100)
        self.assertTrue(all(d <= 0.05 for d in delays))
        self.assertEqual(delays[-1], 0.05)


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

    def test_native_sse_reconnect_last_event_id_dedupe_and_stale(self):
        calls = []

        def sse_handler(path):
            calls.append(path)
            n = len(calls)
            if n == 1:
                body = 'event: snapshot\nid: 10\ndata: {"snapshotId":10,"stale":false}\n\n'.encode()
            else:
                body = (
                    'event: snapshot\nid: 10\ndata: {"snapshotId":10,"stale":false}\n\n'
                    'event: snapshot\nid: 11\ndata: {"snapshotId":11,"stale":true}\n\n'
                    'event: snapshot\nid: 12\ndata: {"snapshotId":12,"stale":false}\n\n'
                ).encode()
            return 200, body, "text/event-stream"

        # Capture Last-Event-ID headers explicitly via a custom server.
        seen_last_event_id = []

        class Handler(BaseHTTPRequestHandler):
            def do_GET(self):
                seen_last_event_id.append(self.headers.get("Last-Event-ID"))
                status, body, ctype = sse_handler(self.path)
                self.send_response(status)
                self.send_header("Content-Type", ctype)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, format, *args):
                pass

        httpd = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        t = threading.Thread(target=httpd.serve_forever, daemon=True)
        t.start()
        base = f"http://127.0.0.1:{httpd.server_address[1]}"
        try:
            events = list(client.stream_native_sse(
                base, max_events=3, max_reconnects=2, reconnect_delay=0.01, sleep=lambda _s: None
            ))
            self.assertEqual([e["id"] for e in events], ["10", "11", "12"])
            self.assertEqual([e["stale"] for e in events], [False, True, False])
            self.assertEqual(events[1]["json"]["snapshotId"], 11)
            self.assertEqual(seen_last_event_id, [None, "10"])
            self.assertTrue(all(p == "/api/v1/events" for p in calls))

            with self.assertRaises(client.StaleSnapshotError):
                for _ in client.stream_native_sse(
                    base, max_events=3, max_reconnects=0, fail_on_stale=True, sleep=lambda _s: None
                ):
                    pass
        finally:
            httpd.shutdown()
            httpd.server_close()
            t.join(timeout=5)

    def test_docs_and_source_claim_native_sse(self):
        src = Path(client.__file__).read_text(encoding="utf-8")
        self.assertNotIn("no native SSE", src)
        self.assertNotIn("no built-in SSE", src)
        self.assertIn("/api/v1/events", src)


if __name__ == "__main__":
    unittest.main(verbosity=2)
