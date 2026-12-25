import test from 'node:test';
import assert from 'node:assert/strict';
import http from 'node:http';
import {
  SnapshotUnavailableError,
  getSnapshot,
  getMainPlayer,
  mainPlayerFromSnapshot,
  waitForFreshSnapshot,
  parseSSE,
  validateBaseURL,
  synthesizeSnapshotSSE,
  streamNativeSSE,
  StaleSnapshotError,
} from './client.mjs';

function startServer(handler) {
  return new Promise((resolve) => {
    const server = http.createServer(handler);
    server.listen(0, '127.0.0.1', () => {
      resolve({
        url: `http://127.0.0.1:${server.address().port}`,
        close: () => new Promise((r) => server.close(r)),
      });
    });
  });
}

const unavailable = (res) => {
  res.writeHead(503, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify({ error: { code: 'snapshot_unavailable', message: 'no snapshot available yet' } }));
};
const sendJSON = (res, code, obj) => {
  res.writeHead(code, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify(obj));
};
const snap = (stale, id, main = null) => ({
  snapshotId: id, build: "3.4.95041", stale,
  mainPlayer: main, units: [{ unitType: 0, unitId: 5, name: 'Decoy' }], warnings: [],
});

test('503 raises typed error and stale snapshot is preserved', async () => {
  const srv = await startServer((req, res) => unavailable(res));
  try {
    await assert.rejects(getSnapshot({ baseURL: srv.url }), (err) => {
      assert.ok(err instanceof SnapshotUnavailableError);
      assert.equal(err.status, 503);
      return true;
    });
  } finally {
    await srv.close();
  }

  const srv2 = await startServer((req, res) =>
    sendJSON(res, 200, snap(true, 7, { name: 'Hero', level: 12 })));
  try {
    const s = await getSnapshot({ baseURL: srv2.url, types: '0,1', limit: 10 });
    assert.equal(s.stale, true);
    assert.equal(getMainPlayer(s).name, 'Hero');
  } finally {
    await srv2.close();
  }
});

test('mainPlayer never guessed from units and loopback enforced', async () => {
  assert.equal(mainPlayerFromSnapshot({ mainPlayer: null, units: [{ name: 'Decoy' }] }), null);
  assert.throws(() => validateBaseURL('http://example.com'), /loopback/i);
  assert.throws(() => validateBaseURL('http://127.0.0.1:8765/path'), /path|query/i);
});

test('loopback URLs strictly parse IPv4/IPv6 and reject userinfo for base and SSE URLs', async () => {
  for (const good of [
    'http://127.0.0.1:8765', 'http://127.255.255.254', 'http://localhost:8765', 'http://[::1]:8765',
  ]) {
    assert.equal(validateBaseURL(good), new URL(good).origin);
  }
  for (const bad of [
    'http://127.evil.example', 'http://127.0.0.256', 'http://127.1', 'http://127.0.0.01',
    'http://0x7f.0.0.1', 'http://2130706433', 'http://user:pass@127.0.0.1',
    'http://user@localhost:8765', 'http://@127.0.0.1:8765', 'http://[::1]x:8765',
  ]) {
    assert.throws(() => validateBaseURL(bad), undefined, `expected base rejection: ${bad}`);
  }
  for (const badSSE of [
    'http://127.evil.example/api/v1/events', 'http://user:pass@127.0.0.1/api/v1/events',
    'http://@127.0.0.1/api/v1/events', 'http://127.1/api/v1/events',
  ]) {
    await assert.rejects(async () => {
      for await (const _ of streamNativeSSE({ sseURL: badSSE, maxReconnects: 0 })) void _;
    }, undefined, `expected SSE rejection: ${badSSE}`);
  }
});

test('HTTP and SSE clients refuse redirects without contacting redirect target', async () => {
  let targetHits = 0;
  const target = await startServer((req, res) => { targetHits += 1; sendJSON(res, 200, snap(false, 99)); });
  const redirector = await startServer((req, res) => {
    res.writeHead(302, { Location: `${target.url}/api/v1/events` });
    res.end();
  });
  try {
    await assert.rejects(getSnapshot({ baseURL: redirector.url }));
    await assert.rejects(async () => {
      for await (const _ of streamNativeSSE({ baseURL: redirector.url, maxReconnects: 0, sleep: async () => {} })) void _;
    });
    assert.equal(targetHits, 0);
  } finally {
    await redirector.close();
    await target.close();
  }
});

test('SSE media type must parse as text/event-stream, not a prefix lookalike', async () => {
  for (const ctype of ['text/event-streaming', 'text/event-stream2; charset=utf-8', 'application/octet-stream']) {
    const srv = await startServer((req, res) => {
      res.writeHead(200, { 'Content-Type': ctype });
      res.end('event: snapshot\ndata: {"stale":false}\n\n');
    });
    try {
      await assert.rejects(async () => {
        for await (const _ of streamNativeSSE({ baseURL: srv.url, maxEvents: 1, maxReconnects: 0, sleep: async () => {} })) void _;
      }, /Content-Type/i);
    } finally {
      await srv.close();
    }
  }
});

test('waitForFreshSnapshot polls through 503 and stale', async () => {
  const steps = [0, 1, 2];
  const srv = await startServer((req, res) => {
    const step = steps.length > 1 ? steps.shift() : steps[0];
    if (step === 0) return unavailable(res);
    if (step === 1) return sendJSON(res, 200, snap(true, 1));
    return sendJSON(res, 200, snap(false, 2, { name: 'Hero' }));
  });
  try {
    const fresh = await waitForFreshSnapshot({ baseURL: srv.url, timeoutMs: 5000, pollIntervalMs: 10 });
    assert.equal(fresh.snapshotId, 2);
    assert.equal(fresh.stale, false);
  } finally {
    await srv.close();
  }
});

test('SSE parser handles chunks split mid-line, CRLF, comments, multiline data and limits', async () => {
  const srv = await startServer((req, res) => {
    res.writeHead(200, { 'Content-Type': 'text/event-stream' });
    const chunks = [
      ': keepalive\r\nevent: snap\r\nid: 9\r\nda',
      'ta: {"a":\r\ndata: 1}\r\n\r\ndata: second\n\n',
    ];
    // Write raw byte slices to force splits regardless of string boundaries.
    res.write(Buffer.from(chunks[0], 'utf8'));
    setTimeout(() => res.end(Buffer.from(chunks[1], 'utf8')), 10);
  });
  try {
    const response = await fetch(srv.url);
    const events = [];
    for await (const ev of parseSSE(response.body)) events.push(ev);
    assert.equal(events.length, 2);
    assert.deepEqual(events[0], { event: 'snap', data: '{"a":\n1}', id: '9' });
    // Per SSE spec the last event ID persists across events until reset by an empty `id:` field.
    assert.deepEqual(events[1], { event: 'message', data: 'second', id: '9' });

    const huge = new ReadableStream({
      start(c) {
        c.enqueue(new TextEncoder().encode('data: ' + 'x'.repeat(500) + '\n\n'));
        c.close();
      },
    });
    await assert.rejects(async () => {
      for await (const _ of parseSSE(huge, { maxLineBytes: 64 })) void _;
    }, /limit/i);
  } finally {
    await srv.close();
  }
});

test('synthesizeSnapshotSSE emits SSE for unavailable, stale and fresh states', async () => {
  const steps = [0, 1, 2];
  const srv = await startServer((req, res) => {
    const step = steps.length > 1 ? steps.shift() : steps[0];
    if (step === 0) return unavailable(res);
    if (step === 1) return sendJSON(res, 200, snap(true, 1));
    return sendJSON(res, 200, snap(false, 2, { name: 'Hero' }));
  });
  try {
    let wire = '';
    const count = await synthesizeSnapshotSSE({
      baseURL: srv.url, intervalMs: 5, count: 3,
      write: (chunk) => { wire += chunk; },
    });
    assert.equal(count, 3);
    const events = [];
    const stream = new Response(wire).body;
    for await (const ev of parseSSE(stream)) events.push(ev.event);
    assert.deepEqual(events, ['unavailable', 'stale', 'snapshot']);
  } finally {
    await srv.close();
  }
});

test('streamNativeSSE uses /api/v1/events, reconnects with Last-Event-ID, dedupes and handles stale', async () => {
  const seenIds = [];
  const paths = [];
  let calls = 0;
  const srv = await startServer((req, res) => {
    paths.push(req.url);
    seenIds.push(req.headers['last-event-id'] || null);
    calls += 1;
    res.writeHead(200, { 'Content-Type': 'text/event-stream; charset=utf-8' });
    if (calls === 1) {
      res.end('event: snapshot\nid: 10\ndata: {"snapshotId":10,"stale":false}\n\n');
    } else {
      res.end(
        'event: snapshot\nid: 10\ndata: {"snapshotId":10,"stale":false}\n\n' +
        'event: snapshot\nid: 11\ndata: {"snapshotId":11,"stale":true}\n\n' +
        'event: snapshot\nid: 12\ndata: {"snapshotId":12,"stale":false}\n\n',
      );
    }
  });
  try {
    const events = [];
    for await (const ev of streamNativeSSE({
      baseURL: srv.url, maxEvents: 3, maxReconnects: 2, reconnectDelayMs: 1, sleep: async () => {},
    })) {
      events.push(ev);
    }
    assert.deepEqual(events.map((e) => e.id), ['10', '11', '12']);
    assert.deepEqual(events.map((e) => e.stale), [false, true, false]);
    assert.equal(events[1].json.snapshotId, 11);
    assert.deepEqual(seenIds.slice(0, 2), [null, '10']);
    assert.ok(paths.every((p) => p === '/api/v1/events'));

    await assert.rejects(async () => {
      for await (const _ of streamNativeSSE({
        baseURL: srv.url, maxEvents: 5, maxReconnects: 0, failOnStale: true, sleep: async () => {},
      })) void _;
    }, StaleSnapshotError);
  } finally {
    await srv.close();
  }
});

test('examples source documents native SSE rather than claiming none exists', async () => {
  const { readFile } = await import('node:fs/promises');
  const src = await readFile(new URL('./client.mjs', import.meta.url), 'utf8');
  assert.ok(!src.includes('no native SSE route'));
  assert.ok(src.includes('/api/v1/events'));
});
