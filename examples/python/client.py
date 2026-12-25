#!/usr/bin/env python3
"""Stdlib-only read-only d2rradar HTTP client example (Python 3.10+).

Covers snapshot fetching, mainPlayer selection, stale/503 handling and SSE:
- get_snapshot / get_health: JSON GET helpers against loopback HTTP API.
- main_player_from_snapshot: returns ONLY snapshot['mainPlayer'] (never guesses
  from units[], where inactive player records can share a character name).
- wait_for_fresh_snapshot: retries through 503 snapshot_unavailable and stale=true.
- iter_sse / stream_native_sse: bounded SSE parser and native /api/v1/events
  consumer with bounded reconnects, Last-Event-ID resume and stale handling.
- stream_snapshots_sse: optional testing utility synthesizing SSE from polling.

CLI usage:
  python examples/python/client.py --mode snapshot
  python examples/python/client.py --mode player
  python examples/python/client.py --mode sse --count 5
  python examples/python/client.py --mode sse --synthetic-sse --count 3  # testing only
"""
from __future__ import annotations

import argparse
import http.client
import ipaddress
import json
import sys
import time
from typing import Any, Callable, Iterator, BinaryIO
import urllib.error
import urllib.parse
import urllib.request

DEFAULT_BASE_URL = "http://127.0.0.1:8765"
MAX_ERROR_BODY = 64 * 1024


class ApiError(Exception):
    def __init__(self, message: str, status: int = 0, code: str = "") -> None:
        super().__init__(message)
        self.status = status
        self.code = code


class SnapshotUnavailable(ApiError):
    """Raised on HTTP 503 error.code == snapshot_unavailable (no capture published yet)."""


class FreshSnapshotTimeout(TimeoutError):
    """Raised when wait_for_fresh_snapshot expires while still 503 or stale."""


class StaleSnapshotError(ApiError):
    """Raised when native SSE delivers a stale snapshot while fail_on_stale is set."""

    def __init__(self, message: str = "native SSE snapshot is stale") -> None:
        super().__init__(message, 200, "stale_snapshot")


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


_OPENER = urllib.request.build_opener(_NoRedirectHandler())


def _media_type(value: str) -> str:
    return value.split(";", 1)[0].strip().lower()


def _has_userinfo(parts: urllib.parse.SplitResult) -> bool:
    return parts.username is not None or parts.password is not None or "@" in parts.netloc


def validate_base_url(base_url: str) -> str:
    parts = urllib.parse.urlsplit(base_url)
    if parts.scheme not in ("http", "https") or not parts.hostname:
        raise ValueError("base URL must use http or https with a loopback host")
    if _has_userinfo(parts):
        raise ValueError("base URL must not contain userinfo")
    host = parts.hostname
    is_loopback = host.lower() == "localhost"
    try:
        is_loopback = is_loopback or ipaddress.ip_address(host).is_loopback
    except ValueError:
        pass
    if not is_loopback:
        raise ValueError("base URL host must be loopback (127.0.0.1, localhost or ::1)")
    if parts.path or parts.query or parts.fragment:
        raise ValueError("base URL must not contain a path, query or fragment (e.g. http://127.0.0.1:8765)")
    return urllib.parse.urlunsplit((parts.scheme, parts.netloc, "", "", ""))


def _request_json(base_url: str, path: str, query: dict[str, Any] | None, timeout: float) -> dict[str, Any]:
    base = validate_base_url(base_url)
    url = base + path
    if query:
        url += "?" + urllib.parse.urlencode(query)
    req = urllib.request.Request(url, method="GET", headers={"Accept": "application/json"})
    try:
        with _OPENER.open(req, timeout=timeout) as resp:
            data = json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as exc:
        raw = exc.read(MAX_ERROR_BODY)
        exc.close()
        code = ""
        try:
            code = str(json.loads(raw.decode("utf-8", "replace")).get("error", {}).get("code", ""))
        except (ValueError, AttributeError):
            code = ""
        if exc.code == 503 and code == "snapshot_unavailable":
            raise SnapshotUnavailable("snapshot not published yet (HTTP 503 snapshot_unavailable)", 503, code) from None
        raise ApiError(f"API request failed: HTTP {exc.code}" + (f" ({code})" if code else ""), exc.code, code) from None
    except urllib.error.URLError as exc:
        raise ApiError(f"cannot reach loopback d2rradar API: {exc.reason}") from None
    if not isinstance(data, dict):
        raise ApiError("expected a JSON object response")
    return data


def get_health(base_url: str = DEFAULT_BASE_URL, timeout: float = 5.0) -> dict[str, Any]:
    return _request_json(base_url, "/health", None, timeout)


def get_snapshot(
    base_url: str = DEFAULT_BASE_URL,
    types: str | None = None,
    limit: int | None = None,
    timeout: float = 5.0,
) -> dict[str, Any]:
    """Fetch a snapshot. Returns stale snapshots with stale=True; raises SnapshotUnavailable on 503."""
    query: dict[str, Any] = {}
    if types is not None:
        query["types"] = types
    if limit is not None:
        if limit < 1 or limit > 1024:
            raise ValueError("limit must be in 1..1024")
        query["limit"] = limit
    snap = _request_json(base_url, "/api/v1/snapshot", query or None, timeout)
    snap["stale"] = bool(snap.get("stale", True))
    return snap


def main_player_from_snapshot(snapshot: dict[str, Any]) -> dict[str, Any] | None:
    """Return mainPlayer only; never fall back to player-category units (may be inactive records)."""
    player = snapshot.get("mainPlayer")
    return player if isinstance(player, dict) else None


def wait_for_fresh_snapshot(
    base_url: str = DEFAULT_BASE_URL,
    timeout: float = 30.0,
    poll_interval: float = 0.5,
    types: str | None = None,
    limit: int | None = None,
) -> dict[str, Any]:
    deadline = time.monotonic() + timeout
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise FreshSnapshotTimeout(f"no fresh non-stale snapshot within {timeout:g}s")
        try:
            snap = get_snapshot(base_url, types=types, limit=limit, timeout=min(5.0, max(0.05, remaining)))
            if not snap["stale"]:
                return snap
        except SnapshotUnavailable:
            pass
        time.sleep(min(poll_interval, max(0.0, deadline - time.monotonic())))


def iter_sse(
    stream: BinaryIO,
    max_line_bytes: int = 64 * 1024,
    max_event_bytes: int = 1024 * 1024,
) -> Iterator[dict[str, str]]:
    """Parse Server-Sent Events frames from a binary file-like object.

    Handles CRLF/LF, comments, multiline data, event IDs and bounds line/event memory.
    Incomplete trailing events at EOF are discarded per the SSE specification.
    """
    event_type = ""
    last_id = ""
    data_lines: list[str] = []
    data_bytes = 0

    while True:
        raw = stream.readline(max_line_bytes + 1)
        if not raw:
            break
        if len(raw) > max_line_bytes:
            raise ValueError(f"SSE line exceeds {max_line_bytes} byte limit")
        line = raw.decode("utf-8", "replace")
        line = line.rstrip("\r\n") if line.endswith("\n") else line.rstrip("\r")
        if line == "":
            if data_lines:
                yield {
                    "event": event_type or "message",
                    "data": "\n".join(data_lines),
                    "id": last_id,
                }
            event_type = ""
            data_lines = []
            data_bytes = 0
            continue
        if line.startswith(":"):
            continue
        if ":" in line:
            field, value = line.split(":", 1)
            if value.startswith(" "):
                value = value[1:]
        else:
            field, value = line, ""
        if field == "event":
            event_type = value
        elif field == "data":
            data_bytes += len(value.encode("utf-8")) + 1
            if data_bytes > max_event_bytes:
                raise ValueError(f"SSE event data exceeds {max_event_bytes} byte limit")
            data_lines.append(value)
        elif field == "id" and "\x00" not in value:
            last_id = value


def _validate_sse_url(sse_url: str) -> str:
    parts = urllib.parse.urlsplit(sse_url)
    host = (parts.hostname or "").lower()
    is_loopback = host == "localhost"
    try:
        is_loopback = is_loopback or ipaddress.ip_address(host).is_loopback
    except ValueError:
        pass
    if parts.scheme not in ("http", "https") or not is_loopback:
        raise ValueError("SSE URL must use http(s) on a loopback host")
    if _has_userinfo(parts):
        raise ValueError("SSE URL must not contain userinfo")
    if parts.fragment:
        raise ValueError("SSE URL must not contain a fragment")
    return sse_url


def format_sse(event: str, data: str, event_id: str | None = None) -> str:
    safe_event = event.replace("\r", "").replace("\n", "") or "message"
    lines = data.split("\n")
    body = "".join(f"data: {line}\n" for line in lines)
    id_line = ""
    if event_id:
        safe_id = str(event_id).replace("\r", "").replace("\n", "")
        id_line = f"id: {safe_id}\n"
    return f"event: {safe_event}\n{id_line}{body}\n"


def consume_sse(
    sse_url: str,
    timeout: float = 30.0,
    max_events: int | None = None,
    last_event_id: str | None = None,
) -> Iterator[dict[str, str]]:
    """Consume one SSE connection without reconnecting (bounded parser limits)."""
    url = _validate_sse_url(sse_url)
    headers = {"Accept": "text/event-stream"}
    if last_event_id:
        headers["Last-Event-ID"] = last_event_id
    req = urllib.request.Request(url, method="GET", headers=headers)
    try:
        resp = _OPENER.open(req, timeout=timeout)
    except urllib.error.HTTPError as exc:
        exc.close()
        raise ApiError(f"SSE endpoint returned HTTP {exc.code} (expected native /api/v1/events)", exc.code) from None
    with resp:
        ctype = resp.headers.get("Content-Type", "")
        if _media_type(ctype) != "text/event-stream":
            raise ApiError(f"SSE endpoint returned Content-Type {ctype!r}, expected text/event-stream")
        count = 0
        for ev in iter_sse(resp):
            yield ev
            count += 1
            if max_events is not None and max_events > 0 and count >= max_events:
                break


def stream_native_sse(
    base_url: str = DEFAULT_BASE_URL,
    *,
    sse_url: str | None = None,
    timeout: float = 30.0,
    max_events: int | None = None,
    max_reconnects: int = 5,
    reconnect_delay: float = 0.25,
    max_reconnect_delay: float = 5.0,
    fail_on_stale: bool = False,
    sleep: Callable[[float], None] = time.sleep,
) -> Iterator[dict[str, Any]]:
    """Stream native /api/v1/events SSE frames with bounded reconnect and stale handling.

    Yields dicts with keys event, id, data, json (decoded payload or None) and stale.
    Reconnects at most max_reconnects times with capped exponential backoff, sending
    Last-Event-ID on resume and skipping replayed IDs. Parser size violations and
    stale failures under fail_on_stale raise immediately (never retried).
    """
    url = _validate_sse_url(sse_url) if sse_url else validate_base_url(base_url) + "/api/v1/events"
    if max_reconnects < 0:
        raise ValueError("max_reconnects must be >= 0")
    last_sent_id = ""
    recent_ids: list[str] = []
    recent_set: set[str] = set()
    delivered = 0
    reconnects = 0
    last_error: Exception | None = None

    while True:
        headers = {"Accept": "text/event-stream"}
        if last_sent_id:
            headers["Last-Event-ID"] = last_sent_id
        req = urllib.request.Request(url, method="GET", headers=headers)
        try:
            resp = _OPENER.open(req, timeout=timeout)
            with resp:
                ctype = resp.headers.get("Content-Type", "")
                if _media_type(ctype) != "text/event-stream":
                    raise ApiError(f"SSE endpoint returned Content-Type {ctype!r}, expected text/event-stream")
                for ev in iter_sse(resp):
                    ev_id = ev["id"]
                    if ev_id and ev_id in recent_set:
                        last_sent_id = ev_id
                        continue
                    parsed: Any = None
                    try:
                        parsed = json.loads(ev["data"])
                    except ValueError:
                        parsed = None
                    stale = bool(parsed.get("stale", False)) if isinstance(parsed, dict) else False
                    if ev_id:
                        last_sent_id = ev_id
                        recent_ids.append(ev_id)
                        recent_set.add(ev_id)
                        if len(recent_ids) > 256:
                            old = recent_ids.pop(0)
                            if old not in recent_ids:
                                recent_set.discard(old)
                    if fail_on_stale and stale:
                        raise StaleSnapshotError()
                    yield {"event": ev["event"], "id": ev_id, "data": ev["data"], "json": parsed, "stale": stale}
                    delivered += 1
                    if max_events is not None and max_events > 0 and delivered >= max_events:
                        return
        except urllib.error.HTTPError as exc:
            exc.close()
            if exc.code != 429 and exc.code < 500:
                raise ApiError(f"SSE endpoint returned HTTP {exc.code} (expected native /api/v1/events)", exc.code) from None
            last_error = ApiError(f"SSE endpoint returned retryable HTTP {exc.code}", exc.code)
        except (StaleSnapshotError, ApiError, ValueError):
            raise
        except (urllib.error.URLError, TimeoutError, ConnectionError, http.client.HTTPException, OSError) as exc:
            last_error = exc

        # Clean EOF before max_events also reaches here: reconnect within budget.
        if reconnects >= max_reconnects:
            detail = f": {last_error}" if last_error is not None else " (stream closed by peer)"
            raise ApiError(f"SSE stream disconnected and max reconnects ({max_reconnects}) exhausted{detail}")
        delay = min(max_reconnect_delay, reconnect_delay * (2 ** min(reconnects, 16)))
        reconnects += 1
        if delay > 0:
            sleep(delay)


def stream_snapshots_sse(
    base_url: str = DEFAULT_BASE_URL,
    emit: Callable[[str], Any] | None = None,
    count: int | None = None,
    interval: float = 0.5,
) -> int:
    """Optional testing utility: emit SSE frames synthesized from /api/v1/snapshot polling.

    Native /api/v1/events is the primary SSE transport; use this only to test SSE
    wire consumers against synthetic unavailable/stale/snapshot states offline.
    Event names: unavailable (HTTP 503), stale (200 with stale=true), snapshot (fresh).
    count=None or 0 streams until interrupted. Returns number of frames emitted.
    """
    if emit is None:
        emit = lambda text: (sys.stdout.write(text), sys.stdout.flush())
    emitted = 0
    while count is None or count == 0 or emitted < count:
        try:
            snap = get_snapshot(base_url)
            name = "stale" if snap["stale"] else "snapshot"
            payload: dict[str, Any] = snap
        except SnapshotUnavailable:
            name = "unavailable"
            payload = {"stale": True, "unavailable": True, "status": 503, "code": "snapshot_unavailable"}
        emit(format_sse(name, json.dumps(payload, separators=(",", ":"), ensure_ascii=False)))
        emitted += 1
        if (count is None or count == 0 or emitted < count) and interval > 0:
            time.sleep(interval)
    return emitted


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Read-only d2rradar API example client")
    parser.add_argument("--base-url", default=DEFAULT_BASE_URL)
    parser.add_argument("--mode", choices=("snapshot", "player", "sse"), default="snapshot")
    parser.add_argument("--types", default=None, help="comma-separated unit types, e.g. 0,1")
    parser.add_argument("--limit", type=int, default=None)
    parser.add_argument("--timeout", type=float, default=5.0)
    parser.add_argument("--max-wait", type=float, default=0.0, help="seconds to wait for a fresh snapshot (0 = single fetch)")
    parser.add_argument("--fail-on-stale", action="store_true", help="exit code 3 when snapshot or native SSE snapshot is stale")
    parser.add_argument("--sse-url", default=None, help="optional loopback SSE URL override (default: <base-url>/api/v1/events)")
    parser.add_argument("--synthetic-sse", action="store_true", help="testing utility: synthesize SSE from polling instead of native SSE")
    parser.add_argument("--max-reconnects", type=int, default=5, help="max native SSE reconnect attempts (default 5; 0 disables reconnect)")
    parser.add_argument("--count", type=int, default=0, help="max SSE frames/events to print (0 = unlimited)")
    args = parser.parse_args(argv)

    try:
        if args.mode == "sse":
            if args.synthetic_sse:
                stream_snapshots_sse(args.base_url, count=args.count or None, interval=0.5)
                return 0
            try:
                for ev in stream_native_sse(
                    args.base_url,
                    sse_url=args.sse_url,
                    timeout=max(args.timeout, 30.0),
                    max_events=args.count if args.count > 0 else None,
                    max_reconnects=args.max_reconnects,
                    fail_on_stale=args.fail_on_stale,
                ):
                    sys.stdout.write(format_sse(ev["event"], ev["data"], ev["id"]))
                    sys.stdout.flush()
                return 0
            except StaleSnapshotError:
                print("warning: native SSE snapshot is stale", file=sys.stderr)
                return 3

        if args.max_wait > 0:
            snap = wait_for_fresh_snapshot(args.base_url, timeout=args.max_wait, types=args.types, limit=args.limit)
        else:
            snap = get_snapshot(args.base_url, types=args.types, limit=args.limit, timeout=args.timeout)
        if args.mode == "player":
            player = main_player_from_snapshot(snap)
            print(json.dumps({"stale": snap["stale"], "mainPlayer": player}, indent=2, ensure_ascii=False))
        else:
            print(json.dumps(snap, indent=2, ensure_ascii=False))
        if snap["stale"]:
            print("warning: snapshot is stale (retained from earlier poll)", file=sys.stderr)
            if args.fail_on_stale:
                return 3
        return 0
    except (SnapshotUnavailable, FreshSnapshotTimeout) as exc:
        print(json.dumps({"error": "snapshot_unavailable", "retryable": True, "detail": str(exc)}), file=sys.stderr)
        return 2
    except (ApiError, ValueError) as exc:
        print(f"error: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
