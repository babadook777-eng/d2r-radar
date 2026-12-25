#!/usr/bin/env node
/**
 * Read-only d2rradar HTTP client example (Node.js 18+ ESM, zero dependencies).
 *
 * Covers snapshot, mainPlayer, stale/503 handling and native SSE streaming from
 * /api/v1/events (bounded parser, reconnect, Last-Event-ID and stale handling).
 * Note: d2rradar sends no CORS headers, so run this in Node.js or a local backend
 * script rather than a cross-origin browser page.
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

export class StaleSnapshotError extends ApiError {
  constructor(message = 'native SSE snapshot is stale') {
    super(message, 200, 'stale_snapshot');
    this.name = 'StaleSnapshotError';
  }
}

function rawAuthority(raw) {
  const m = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\/([^/?#]*)/.exec(String(raw));
  if (!m) return null;
  const authority = m[1];
  if (authority.includes('@')) return { userinfo: true, host: '' };
  if (authority.startsWith('[')) {
    const close = authority.indexOf(']');
    if (close < 0) return { userinfo: false, host: '' };
    const tail = authority.slice(close + 1);
    return { userinfo: false, host: (!tail || tail.startsWith(':')) ? authority.slice(0, close + 1).toLowerCase() : '' };
  }
  const colon = authority.indexOf(':');
  return { userinfo: false, host: (colon >= 0 ? authority.slice(0, colon) : authority).toLowerCase() };
}

function isLoopbackHost(host) {
  if (host === 'localhost' || host === '::1' || host === '[::1]') return true;
  const parts = host.split('.');
  if (parts.length !== 4 || parts[0] !== '127') return false;
  return parts.every((part) => /^(0|[1-9]\d{0,2})$/.test(part) && Number(part) <= 255);
}

function validateLoopbackURL(raw, label) {
  let u;
  try {
    u = new URL(raw);
  } catch {
    throw new Error(`invalid ${label}`);
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') throw new Error(`${label} must use http or https`);
  const auth = rawAuthority(raw);
  if (u.username || u.password || auth?.userinfo) throw new Error(`${label} must not contain userinfo`);
  if (!auth || !isLoopbackHost(auth.host)) throw new Error(`${label} host must be loopback`);
  return u;
}

export function validateBaseURL(baseURL = DEFAULT_BASE_URL) {
  const u = validateLoopbackURL(baseURL, 'base URL');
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
    redirect: 'error',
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
        try { await reader.cancel(); } catch { /* already closed/cancelled */ }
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

export function encodeSSE(event, payload, id) {
  const safeEvent = String(event || 'message').replace(/[\r\n]/g, '');
  const data = typeof payload === 'string' ? payload : JSON.stringify(payload);
  const body = data.split('\n').map((line) => `data: ${line}\n`).join('');
  const idLine = id ? `id: ${String(id).replace(/[\r\n]/g, '')}\n` : '';
  return `event: ${safeEvent}\n${idLine}${body}\n`;
}

function validateSSEURL(raw) {
  const u = validateLoopbackURL(raw, 'SSE URL');
  if (u.hash) throw new Error('SSE URL must not contain a fragment');
  return u.toString();
}

function mediaType(headers) {
  return (headers.get('content-type') || '').split(';', 1)[0].trim().toLowerCase();
}

/**
 * Primary native SSE consumer for /api/v1/events (or loopback sseURL override).
 * Yields { event, id, data, json, stale } with bounded reconnects (capped exponential
 * backoff), Last-Event-ID resume + replay dedupe, and failOnStale handling.
 */
export async function* streamNativeSSE({
  baseURL = DEFAULT_BASE_URL, sseURL, maxEvents = 0, maxReconnects = 5,
  reconnectDelayMs = 250, maxReconnectDelayMs = 5000, failOnStale = false,
  fetchImpl = fetch, signal, sleep = (ms) => new Promise((r) => setTimeout(r, ms)),
} = {}) {
  const url = sseURL ? validateSSEURL(sseURL) : `${validateBaseURL(baseURL)}/api/v1/events`;
  if (maxReconnects < 0) throw new Error('maxReconnects must be >= 0');
  let lastSentId = '';
  const recentIds = [];
  const recentSet = new Set();
  let delivered = 0;
  let reconnects = 0;
  let lastError = null;

  while (true) {
    if (signal?.aborted) throw new Error('SSE stream aborted');
    const controller = new AbortController();
    const onAbort = () => controller.abort();
    signal?.addEventListener('abort', onAbort, { once: true });
    try {
      const headers = { Accept: 'text/event-stream' };
      if (lastSentId) headers['Last-Event-ID'] = lastSentId;
      const res = await fetchImpl(url, { method: 'GET', redirect: 'error', headers, signal: controller.signal });
      if (!res.ok) {
        const err = new ApiError(`SSE endpoint returned HTTP ${res.status} (expected native /api/v1/events)`, res.status);
        if (res.status !== 429 && (res.status < 500 || res.status >= 600)) throw err;
        lastError = err;
      } else {
        const ctype = mediaType(res.headers);
        if (ctype !== 'text/event-stream') {
          throw new ApiError(`SSE endpoint returned Content-Type ${ctype || '(none)'}`, res.status);
        }
        for await (const ev of parseSSE(res.body)) {
          const evId = ev.id || '';
          if (evId && recentSet.has(evId)) {
            lastSentId = evId;
            continue;
          }
          let parsed = null;
          try { parsed = JSON.parse(ev.data); } catch { parsed = null; }
          const stale = parsed && typeof parsed === 'object' ? Boolean(parsed.stale) : false;
          if (evId) {
            lastSentId = evId;
            recentIds.push(evId);
            recentSet.add(evId);
            if (recentIds.length > 256) {
              const old = recentIds.shift();
              if (!recentIds.includes(old)) recentSet.delete(old);
            }
          }
          if (failOnStale && stale) throw new StaleSnapshotError();
          yield { event: ev.event, id: evId, data: ev.data, json: parsed, stale };
          delivered += 1;
          if (maxEvents > 0 && delivered >= maxEvents) return;
        }
      }
    } catch (err) {
      if (signal?.aborted) throw err;
      if (err instanceof StaleSnapshotError || err instanceof Error && /exceeds size limit/.test(err.message)) throw err;
      if (err instanceof ApiError && err.status && err.status !== 429 && err.status < 500) throw err;
      lastError = err;
    } finally {
      signal?.removeEventListener('abort', onAbort);
      controller.abort();
    }

    if (reconnects >= maxReconnects) {
      throw new ApiError(`SSE stream disconnected and max reconnects (${maxReconnects}) exhausted: ${lastError ? lastError.message : 'stream closed'}`);
    }
    const delay = Math.min(maxReconnectDelayMs, reconnectDelayMs * (2 ** reconnects));
    reconnects += 1;
    if (delay > 0) await sleep(delay);
  }
}

/**
 * Optional testing utility: synthesize SSE frames from polling /api/v1/snapshot.
 * Native /api/v1/events (streamNativeSSE) is the primary SSE transport; use this
 * only to test wire consumers against synthetic unavailable/stale/fresh states.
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

async function cli(argv) {
  const opts = { baseURL: DEFAULT_BASE_URL, mode: 'snapshot', count: 0, timeoutMs: 5000, maxWaitMs: 0, failOnStale: false, maxReconnects: 5, syntheticSSE: false };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const next = () => argv[++i];
    if (a === '--base-url') opts.baseURL = next();
    else if (a === '--mode') opts.mode = next();
    else if (a === '--types') opts.types = next();
    else if (a === '--limit') opts.limit = Number(next());
    else if (a === '--count') opts.count = Number(next());
    else if (a === '--sse-url') opts.sseURL = next();
    else if (a === '--synthetic-sse') opts.syntheticSSE = true;
    else if (a === '--max-reconnects') opts.maxReconnects = Number(next());
    else if (a === '--timeout-ms') opts.timeoutMs = Number(next());
    else if (a === '--max-wait-ms') opts.maxWaitMs = Number(next());
    else if (a === '--fail-on-stale') opts.failOnStale = true;
    else throw new Error(`unknown argument: ${a}`);
  }

  if (opts.mode === 'sse') {
    if (opts.syntheticSSE) {
      await synthesizeSnapshotSSE({ baseURL: opts.baseURL, count: opts.count });
      return 0;
    }
    try {
      for await (const ev of streamNativeSSE({
        baseURL: opts.baseURL, sseURL: opts.sseURL, maxEvents: opts.count,
        maxReconnects: opts.maxReconnects, failOnStale: opts.failOnStale,
      })) {
        process.stdout.write(encodeSSE(ev.event, ev.data, ev.id));
      }
      return 0;
    } catch (err) {
      if (err instanceof StaleSnapshotError) {
        process.stderr.write('warning: native SSE snapshot is stale\n');
        return 3;
      }
      throw err;
    }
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
