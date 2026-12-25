#!/usr/bin/env node
/**
 * Read-only d2rradar HTTP client example (Node.js 18+ ESM, zero dependencies).
 *
 * Covers snapshot, mainPlayer, stale/503 handling and SSE parsing/synthesis.
 * Note: d2rradar serves JSON polling endpoints (no native SSE route) and sends no
 * CORS headers, so run this in Node.js or a local backend script rather than a
 * cross-origin browser page.
 */
import { pathToFileURL } from 'node:url';
import process from 'node:process';

export const DEFAULT_BASE_URL = 'http://127.0.0.1:8765';

export class ApiError extends Error {
  constructor(message, status = 0, code = '') {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export class SnapshotUnavailableError extends ApiError {
  constructor(message = 'snapshot not published yet (HTTP 503 snapshot_unavailable)') {
    super(message, 503, 'snapshot_unavailable');
    this.name = 'SnapshotUnavailableError';
  }
}

function isLoopbackHost(hostname) {
  const h = (hostname || '').toLowerCase();
  if (h === 'localhost' || h === '127.0.0.1' || h === '::1') return true;
  return h.startsWith('127.'); // IPv4 loopback range 127.0.0.0/8
}

export function validateBaseURL(baseURL = DEFAULT_BASE_URL) {
  let u;
  try {
    u = new URL(baseURL);
  } catch {
    throw new Error('invalid base URL');
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') throw new Error('base URL must use http or https');
  if (!isLoopbackHost(u.hostname)) throw new Error('base URL host must be loopback');
  if (u.pathname !== '' && u.pathname !== '/') throw new Error('base URL must not contain a path or query');
  if (u.search || u.hash) throw new Error('base URL must not contain query or fragment');
  return u.origin;
}

export function mainPlayerFromSnapshot(snapshot) {
  if (!snapshot || typeof snapshot !== 'object') return null;
  const p = snapshot.mainPlayer;
  return p && typeof p === 'object' && !Array.isArray(p) ? p : null;
}

// getMainPlayer extracts mainPlayer from an already-fetched snapshot object.
export const getMainPlayer = mainPlayerFromSnapshot;

async function requestJSON({ baseURL = DEFAULT_BASE_URL, path, params, timeoutMs = 5000, fetchImpl = fetch }) {
  const base = validateBaseURL(baseURL);
  const u = new URL(base + path);
  for (const [k, v] of Object.entries(params || {})) {
    if (v !== undefined && v !== null) u.searchParams.set(k, String(v));
  }
  const res = await fetchImpl(u, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    signal: AbortSignal.timeout(Math.max(1, Math.ceil(timeoutMs))),
  });
  if (!res.ok) {
    let code = '';
    try {
      const body = await res.json();
      code = typeof body?.error?.code === 'string' ? body.error.code : '';
    } catch {
      // Non-JSON error body: discard rather than echoing untrusted text.
    }
    if (res.status === 503 && code === 'snapshot_unavailable') {
      throw new SnapshotUnavailableError();
    }
    throw new ApiError(`API request failed: HTTP ${res.status}${code ? ` (${code})` : ''}`, res.status, code);
  }
  const data = await res.json();
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    throw new ApiError('expected a JSON object response', res.status);
  }
  return data;
}

export function getHealth(options = {}) {
  return requestJSON({ ...options, path: '/health' });
}

export async function getSnapshot({ baseURL = DEFAULT_BASE_URL, types, limit, timeoutMs, fetchImpl } = {}) {
  if (limit !== undefined && limit !== null && (limit < 1 || limit > 1024)) {
    throw new Error('limit must be in 1..1024');
  }
  const snap = await requestJSON({
    baseURL, path: '/api/v1/snapshot', timeoutMs, fetchImpl,
    params: { types, limit },
  });
  return { ...snap, stale: Boolean(snap.stale) };
}

export async function fetchMainPlayer(options = {}) {
  const snap = await getSnapshot(options);
  return { stale: snap.stale, mainPlayer: mainPlayerFromSnapshot(snap) };
}

export async function waitForFreshSnapshot({
  baseURL = DEFAULT_BASE_URL, timeoutMs = 30000, pollIntervalMs = 500, types, limit, fetchImpl,
} = {}) {
  const deadline = performance.now() + timeoutMs;
  for (;;) {
    const remaining = deadline - performance.now();
    if (remaining <= 0) throw new ApiError(`no fresh non-stale snapshot within ${timeoutMs}ms`);
    try {
      const snap = await getSnapshot({ baseURL, types, limit, timeoutMs: Math.max(50, Math.min(timeoutMs, remaining)), fetchImpl });
      if (!snap.stale) return snap;
    } catch (err) {
      if (!(err instanceof SnapshotUnavailableError)) throw err;
    }
    await new Promise((r) => setTimeout(r, Math.max(0, Math.min(pollIntervalMs, deadline - performance.now()))));
  }
}

/**
 * Async generator parsing SSE from a WHATWG ReadableStream or async-iterable byte chunks.
 * Handles chunk splits mid-line or mid-UTF-8-codepoint, CRLF, comments and multiline data.
 */
export async function* parseSSE(stream, { maxLineBytes = 64 * 1024, maxEventBytes = 1024 * 1024 } = {}) {
  const decoder = new TextDecoder('utf-8');
  const encoder = new TextEncoder();
  let buffer = '';
  let eventType = '';
  let lastId = '';
  let dataLines = [];
  let dataBytes = 0;

  function handleLine(line) {
    if (line === '') {
      if (dataLines.length > 0) {
        const out = { event: eventType || 'message', data: dataLines.join('\n'), id: lastId };
        eventType = '';
        dataLines = [];
        dataBytes = 0;
        return out;
      }
      eventType = '';
      return null;
    }
    if (line.startsWith(':')) return null;
    const idx = line.indexOf(':');
    let field = idx === -1 ? line : line.slice(0, idx);
    let value = idx === -1 ? '' : line.slice(idx + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    if (field === 'event') eventType = value;
    else if (field === 'data') {
      dataBytes += encoder.encode(value).length + 1;
      if (dataBytes > maxEventBytes) throw new Error(`SSE event data exceeds size limit of ${maxEventBytes}`);
      dataLines.push(value);
    } else if (field === 'id' && !value.includes('\0')) lastId = value;
    return null;
  }

  function* drain(flush = false) {
    for (;;) {
      const nl = buffer.indexOf('\n');
      if (nl === -1) {
        if (encoder.encode(buffer).length > maxLineBytes) {
          throw new Error(`SSE line exceeds size limit of ${maxLineBytes}`);
        }
        if (flush && buffer.length > 0) {
          const line = buffer;
          buffer = '';
          const out = handleLine(line);
          if (out) yield out;
        }
        return;
      }
      const rawLine = buffer.slice(0, nl);
      buffer = buffer.slice(nl + 1);
      if (encoder.encode(rawLine).length > maxLineBytes) {
        throw new Error(`SSE line exceeds size limit of ${maxLineBytes}`);
      }
      const line = rawLine.endsWith('\r') ? rawLine.slice(0, -1) : rawLine;
      const out = handleLine(line);
      if (out) yield out;
    }
  }

  async function* chunks() {
    if (stream && typeof stream.getReader === 'function') {
      const reader = stream.getReader();
      try {
        for (;;) {
          const { value, done } = await reader.read();
          if (done) break;
          yield value;
        }
      } finally {
        reader.releaseLock();
      }
    } else if (stream && typeof stream[Symbol.asyncIterator] === 'function') {
      yield* stream;
    } else {
      throw new Error('stream must be a ReadableStream or async iterable of bytes');
    }
  }

  for await (const chunk of chunks()) {
    buffer += typeof chunk === 'string' ? chunk : decoder.decode(chunk, { stream: true });
    yield* drain(false);
  }
  buffer += decoder.decode();
  yield* drain(true);
}

export function encodeSSE(event, payload) {
  const safeEvent = String(event || 'message').replace(/[\r\n]/g, '');
  const data = typeof payload === 'string' ? payload : JSON.stringify(payload);
  const body = data.split('\n').map((line) => `data: ${line}\n`).join('');
  return `event: ${safeEvent}\n${body}\n`;
}

/**
 * Synthesize SSE frames from polling /api/v1/snapshot (d2rradar has no native SSE route).
 * Emits event: unavailable (503), event: stale, or event: snapshot (fresh).
 */
export async function synthesizeSnapshotSSE({
  baseURL = DEFAULT_BASE_URL, intervalMs = 500, count = 0,
  write = (s) => process.stdout.write(s), fetchImpl,
} = {}) {
  let emitted = 0;
  for (;;) {
    let name;
    let payload;
    try {
      payload = await getSnapshot({ baseURL, fetchImpl });
      name = payload.stale ? 'stale' : 'snapshot';
    } catch (err) {
      if (!(err instanceof SnapshotUnavailableError)) throw err;
      name = 'unavailable';
      payload = { stale: true, unavailable: true, status: 503, code: 'snapshot_unavailable' };
    }
    write(encodeSSE(name, payload));
    emitted += 1;
    if (count > 0 && emitted >= count) break;
    if (intervalMs > 0) await new Promise((r) => setTimeout(r, intervalMs));
  }
  return emitted;
}

async function streamExternalSSE(sseURL, count = 0) {
  const u = new URL(sseURL);
  if (!isLoopbackHost(u.hostname)) throw new Error('SSE URL host must be loopback');
  const res = await fetch(u, { method: 'GET', headers: { Accept: 'text/event-stream' } });
  if (!res.ok) {
    const hint = res.status === 404 ? ' (d2rradar has no native SSE route; omit --sse-url for synthesized SSE)' : '';
    throw new ApiError(`SSE endpoint returned HTTP ${res.status}${hint}`, res.status);
  }
  const ctype = res.headers.get('content-type') || '';
  if (!ctype.toLowerCase().startsWith('text/event-stream')) {
    throw new ApiError(`SSE endpoint returned Content-Type ${ctype || '(none)'}`, res.status);
  }
  let n = 0;
  for await (const ev of parseSSE(res.body)) {
    process.stdout.write(encodeSSE(ev.event, ev.data));
    n += 1;
    if (count > 0 && n >= count) break;
  }
}

async function cli(argv) {
  const opts = { baseURL: DEFAULT_BASE_URL, mode: 'snapshot', count: 0, timeoutMs: 5000, maxWaitMs: 0, failOnStale: false };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => argv[++i];
    if (a === '--base-url') opts.baseURL = next();
    else if (a === '--mode') opts.mode = next();
    else if (a === '--types') opts.types = next();
    else if (a === '--limit') opts.limit = Number(next());
    else if (a === '--count') opts.count = Number(next());
    else if (a === '--sse-url') opts.sseURL = next();
    else if (a === '--timeout-ms') opts.timeoutMs = Number(next());
    else if (a === '--max-wait-ms') opts.maxWaitMs = Number(next());
    else if (a === '--fail-on-stale') opts.failOnStale = true;
    else throw new Error(`unknown argument: ${a}`);
  }

  if (opts.mode === 'sse') {
    if (opts.sseURL) await streamExternalSSE(opts.sseURL, opts.count);
    else await synthesizeSnapshotSSE({ baseURL: opts.baseURL, count: opts.count });
    return 0;
  }
  const snap = opts.maxWaitMs > 0
    ? await waitForFreshSnapshot({ baseURL: opts.baseURL, timeoutMs: opts.maxWaitMs, types: opts.types, limit: opts.limit })
    : await getSnapshot({ baseURL: opts.baseURL, types: opts.types, limit: opts.limit, timeoutMs: opts.timeoutMs });
  const out = opts.mode === 'player'
    ? { stale: snap.stale, mainPlayer: mainPlayerFromSnapshot(snap) }
    : snap;
  process.stdout.write(JSON.stringify(out, null, 2) + '\n');
  if (snap.stale) {
    process.stderr.write('warning: snapshot is stale (retained from earlier poll)\n');
    if (opts.failOnStale) return 3;
  }
  return 0;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  cli(process.argv.slice(2))
    .then((code) => { process.exitCode = code; })
    .catch((err) => {
      if (err instanceof SnapshotUnavailableError) {
        process.stderr.write(JSON.stringify({ error: 'snapshot_unavailable', retryable: true }) + '\n');
        process.exitCode = 2;
      } else {
        process.stderr.write(`error: ${err.message}\n`);
        process.exitCode = 1;
      }
    });
}
