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
  snapshotId: id, build: 95041, stale,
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
