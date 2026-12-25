'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const dashboard = require('./app.js');

test('all expected asset files exist and stay local', () => {
  for (const file of ['index.html', 'styles.css', 'app.js', 'web.go']) {
    assert.ok(fs.existsSync(path.join(__dirname, file)), file + ' missing');
  }
  const html = fs.readFileSync(path.join(__dirname, 'index.html'), 'utf8');
  const js = fs.readFileSync(path.join(__dirname, 'app.js'), 'utf8');
  assert.ok(!js.includes('innerHTML'));
  assert.ok(!html.includes('http://') && !html.includes('https://'));
});

test('formatNumber and vitalRatio never invent invalid values', () => {
  assert.equal(dashboard.formatNumber(1234567), '1 234 567');
  assert.equal(dashboard.formatNumber(-45), '-45');
  assert.equal(dashboard.formatNumber(null), '—');
  assert.equal(dashboard.vitalRatio(250, 500), 0.5);
  assert.equal(dashboard.vitalRatio(10, 0), null);
  assert.equal(dashboard.vitalRatio(undefined, 100), null);
});

test('computeDistance handles normal coords and unresolved origin', () => {
  const main = { x: 100, y: 200 };
  assert.equal(dashboard.computeDistance({ x: 103, y: 204 }, main), 5);
  assert.equal(dashboard.computeDistance({ x: 10, y: 10 }, { x: 0, y: 0 }), null);
  assert.equal(dashboard.computeDistance({ x: 10, y: 10 }, null), null);
});

test('selectMonsters filters corpses, distance and query, sorts by distance, bounds counts', () => {
  const main = { x: 100, y: 100 };
  const units = [
    { unitType: 1, unitId: 1, txtFileNo: 10, name: '', x: 130, y: 100, isCorpse: false, level: 12 },
    { unitType: 1, unitId: 2, txtFileNo: 11, name: '', x: 105, y: 100, isCorpse: true, level: 9 },
    { unitType: 1, unitId: 3, txtFileNo: 12, name: 'Corpsefire', x: 110, y: 100, isCorpse: false, level: 20 },
    { unitType: 0, unitId: 4, txtFileNo: 0, name: 'Hero', x: 100, y: 100, isCorpse: false }
  ];
  const base = dashboard.selectMonsters(units, main, { hideCorpses: true, maxDistance: 'all' });
  assert.equal(base.items.length, 2);
  assert.equal(base.hiddenCorpses, 1);
  assert.equal(base.items[0].unit.unitId, 3);
  assert.equal(base.items[0].label, 'Corpsefire');
  assert.equal(base.items[1].label, 'Monster #10');

  const radius = dashboard.selectMonsters(units, main, { hideCorpses: false, maxDistance: '15' });
  assert.equal(radius.items.length, 2);
  assert.ok(radius.items.every((it) => it.distance <= 15));

  const q = dashboard.selectMonsters(units, main, { hideCorpses: true, query: 'corpse' });
  assert.equal(q.items.length, 1);
  assert.equal(q.items[0].unit.unitId, 3);
});

test('normalizeSkills accepts skillList, skills map and arrays and deduplicates by id', () => {
  const fromList = dashboard.normalizeSkills({ skillList: [{ id: 35, name: 'Lightning Fury', level: 12, charges: 0 }] });
  assert.deepEqual(fromList, [{ id: 35, name: 'Lightning Fury', level: 12, quantity: 0, charges: 0 }]);
  const fromMap = dashboard.normalizeSkills({ skills: { 35: { id: 35, name: 'Lightning Fury', level: 12 }, 0: { id: 0, name: 'Attack', level: 1 } } });
  assert.equal(fromMap.length, 2);
  assert.equal(fromMap[0].id, 0);
  assert.equal(dashboard.normalizeSkills(null), null);
});

test('selectSkills filters by name/id, level and sorts by level', () => {
  const skills = [
    { id: 0, name: 'Attack', level: 1, quantity: 0, charges: 0 },
    { id: 35, name: 'Lightning Fury', level: 20, quantity: 0, charges: 0 },
    { id: 42, name: 'ChargedItem', level: 5, quantity: 0, charges: 12 }
  ];
  const byLevel = dashboard.selectSkills(skills, { sort: 'level' });
  assert.equal(byLevel[0].id, 35);
  const filtered = dashboard.selectSkills(skills, { query: '35' });
  assert.equal(filtered.length, 1);
  assert.equal(dashboard.selectSkills(skills, { nonzeroOnly: true }).length, 3);
});

test('resolveCharacter merges future player/stats/skills endpoints over snapshot.mainPlayer', () => {
  const snap = {
    mainPlayer: {
      name: 'Hero', class: 1, level: 30, x: 100, y: 200, area: 1,
      life: 400, maxLife: 500, mana: 200, maxMana: 300, stamina: 200, maxStamina: 200,
      statValues: { strength: 35, fireResist: 20 },
      skillList: [{ id: 0, name: 'Attack', level: 1, quantity: 0, charges: 0 }]
    }
  };
  const r = dashboard.resolveCharacter(snap, {
    player: { player: { stateList: [{ id: 2, name: 'Frozen Armor' }], life: 380 } },
    stats: { statValues: { strength: 45, coldResist: 50 }, life: 390 },
    skills: { skills: [{ id: 35, name: 'Lightning Fury', level: 15, charges: 0 }] }
  });
  assert.equal(r.unit.name, 'Hero');
  assert.equal(r.unit.life, 390);
  assert.equal(r.unit.statValues.strength, 45);
  assert.equal(r.unit.statValues.fireResist, 20);
  assert.equal(r.unit.skillList.length, 1);
  assert.equal(r.unit.skillList[0].id, 35);
  assert.equal(dashboard.normalizeStateList(r.unit).available, true);
  assert.equal(dashboard.normalizeStateList(r.unit).items[0].label, 'Frozen Armor');

  assert.equal(dashboard.resolveCharacter({ mainPlayer: null }, {}).unit, null);
});

test('normalizeStateList handles unavailable, empty and object/string/number entries', () => {
  assert.equal(dashboard.normalizeStateList({ stateIds: [2] }).available, false);
  const empty = dashboard.normalizeStateList({ stateList: [] });
  assert.equal(empty.available, true);
  assert.equal(empty.items.length, 0);
  const mixed = dashboard.normalizeStateList({ stateList: ['Blessed Hammer', 4, { id: 7, duration: 120 }] });
  assert.equal(mixed.items.length, 3);
  assert.equal(mixed.items[1].label, 'Effect #4');
  assert.match(mixed.items[2].detail, /120/);
});

test('selectUsefulStats shows present stats including zero, never missing ones', () => {
  const stats = dashboard.selectUsefulStats({ statValues: { defense: 1200, magicFind: 0, fireResist: -20 } });
  assert.equal(stats.length, 2);
  assert.equal(stats.find((s) => s.key === 'magicFind').text, '0%');
});

test('parseSnapshotEvent accepts direct, wrapped and nested event payloads safely', () => {
  const snap = { snapshotId: 5, units: [], mainPlayer: null };
  assert.deepEqual(dashboard.parseSnapshotEvent(JSON.stringify(snap)), snap);
  assert.deepEqual(dashboard.parseSnapshotEvent({ snapshot: snap }), snap);
  assert.equal(dashboard.parseSnapshotEvent('not json'), null);
  assert.equal(dashboard.parseSnapshotEvent({ heartbeat: 1 }), null);
});

test('computeStatusModel exposes attach, stale, degraded and unavailable states in English', () => {
  const fresh = dashboard.computeStatusModel({ health: { attached: true, stale: false }, snapshot: { stale: false } });
  assert.equal(fresh.staleText, 'Data: fresh');
  const stale = dashboard.computeStatusModel({ health: { attached: false, stale: true }, snapshot: { stale: true } });
  assert.match(stale.staleText, /stale/);
  const unavail = dashboard.computeStatusModel({ health: { attached: false, stale: true }, snapshotUnavailable: true });
  assert.match(unavail.note, /503/);
  const failed = dashboard.computeStatusModel({ healthError: 'Network unavailable' });
  assert.equal(failed.apiTone, 'bad');
});

test('createSingleFlight prevents overlapping work for the same endpoint key', async () => {
  const sf = dashboard.createSingleFlight();
  let active = 0;
  let maxActive = 0;
  let calls = 0;
  let release;
  const gate = new Promise((resolve) => { release = resolve; });

  const p1 = sf.run('snapshot', async () => {
    calls++;
    active++;
    maxActive = Math.max(maxActive, active);
    await gate;
    active--;
  });
  const p2 = sf.run('snapshot', async () => { calls++; });
  assert.equal(sf.isPending('snapshot'), true);
  release();
  await Promise.all([p1, p2]);
  assert.equal(calls, 1);
  assert.equal(maxActive, 1);
  assert.equal(sf.isPending('snapshot'), false);

  await sf.run('snapshot', async () => { calls++; });
  assert.equal(calls, 2);
});

test('resolveCharacter never merges extras into absent mainPlayer and ignores cross-snapshot/character extras', () => {
  const absent = dashboard.resolveCharacter({ snapshotId: 5, mainPlayer: null }, {
    player: { snapshotId: 5, mainPlayer: { unitId: 1, name: 'Ghost', life: 100 } },
    stats: { snapshotId: 5, statValues: { strength: 99 } },
    skills: { snapshotId: 5, skillList: [{ id: 35, name: 'Lightning Fury', level: 20 }] }
  });
  assert.equal(absent.unit, null);

  const snap = {
    snapshotId: 10,
    mainPlayer: {
      unitId: 7, name: 'Hero', life: 500, maxLife: 500,
      statValues: { strength: 30 },
      skillList: [{ id: 0, name: 'Attack', level: 1, quantity: 0, charges: 0 }]
    }
  };
  const staleExtras = {
    player: { snapshotId: 9, mainPlayer: { unitId: 7, name: 'Hero', life: 1, stateList: [{ id: 2, name: 'Frozen Armor' }] } },
    stats: { snapshotId: 11, statValues: { strength: 999 } },
    skills: { snapshotId: 8, skillList: [{ id: 35, name: 'Lightning Fury', level: 20 }] }
  };
  const ignored = dashboard.resolveCharacter(snap, staleExtras).unit;
  assert.equal(ignored.life, 500);
  assert.equal(ignored.statValues.strength, 30);
  assert.equal(ignored.skillList[0].id, 0);
  assert.ok(!Array.isArray(ignored.stateList) || ignored.stateList.length === 0);

  // Matching snapshot merges; mismatched character unitId never overwrites base.
  const merged = dashboard.resolveCharacter(snap, {
    stats: { snapshotId: 10, statValues: { strength: 55 } }
  }).unit;
  assert.equal(merged.statValues.strength, 55);

  const wrongChar = dashboard.resolveCharacter(snap, {
    player: { snapshotId: 10, mainPlayer: { unitId: 99, name: 'Other', life: 12 } }
  }).unit;
  assert.equal(wrongChar.life, 500);
  assert.equal(wrongChar.name, 'Hero');
});

test('extras state handles new snapshot, lobby transition, late responses, 404 and errors', () => {
  const snapA = { snapshotId: 100, mainPlayer: { unitId: 7, name: 'Alpha', life: 400, statValues: { strength: 20 } } };
  const ex = dashboard.createExtrasState();
  const ctxA = dashboard.syncExtrasSnapshot(ex, snapA, 1000);

  assert.equal(dashboard.applyExtraSuccess(ex, 'player', { snapshotId: 100, mainPlayer: { unitId: 7, life: 450, stateList: [{ id: 2, name: 'Armor' }] } }, ctxA, 1010), true);
  assert.equal(dashboard.applyExtraSuccess(ex, 'stats', { snapshotId: 100, statValues: { strength: 88 } }, ctxA, 1010), true);
  assert.equal(dashboard.resolveCharacter(snapA, ex).unit.statValues.strength, 88);
  assert.equal(dashboard.resolveCharacter(snapA, ex).unit.life, 450);

  // New snapshot for same character: old-snapshot extras no longer merged and stale cache dropped.
  const snapA2 = { snapshotId: 101, mainPlayer: { unitId: 7, name: 'Alpha', life: 410, statValues: { strength: 21 } } };
  const ctxA2 = dashboard.syncExtrasSnapshot(ex, snapA2, 2000);
  assert.equal(ex.player, null);
  assert.equal(ex.stats, null);
  assert.equal(dashboard.resolveCharacter(snapA2, ex).unit.statValues.strength, 21);

  // Late success from previous snapshot generation cannot repopulate cache.
  assert.equal(dashboard.applyExtraSuccess(ex, 'stats', { snapshotId: 100, statValues: { strength: 999 } }, ctxA, 2010), false);
  assert.equal(ex.stats, null);
  // Response whose own snapshotId mismatches current snapshot is refused even in same generation.
  assert.equal(dashboard.applyExtraSuccess(ex, 'stats', { snapshotId: 100, statValues: { strength: 999 } }, ctxA2, 2010), false);
  assert.equal(ex.stats, null);

  assert.equal(dashboard.applyExtraSuccess(ex, 'stats', { snapshotId: 101, statValues: { strength: 33 } }, ctxA2, 2020), true);
  // Late error from an old request generation cannot wipe fresh extras.
  assert.equal(dashboard.applyExtraError(ex, 'stats', { status: 404, code: 'player_not_found' }, ctxA, 2030), false);
  assert.ok(ex.stats !== null);

  // 404 clears retained extras and schedules retry without marking endpoint permanently unsupported.
  assert.equal(dashboard.applyExtraError(ex, 'stats', { status: 404, code: 'player_not_found' }, ctxA2, 2040), true);
  assert.equal(ex.stats, null);
  assert.equal(ex.supported.stats, true);
  assert.ok(ex.nextTry.stats > 2040 && ex.nextTry.stats <= 2040 + 10000);

  // 405 marks unsupported separately.
  assert.equal(dashboard.applyExtraError(ex, 'skills', { status: 405 }, ctxA2, 2050), true);
  assert.equal(ex.supported.skills, false);

  // Generic error never overwrites stored extras with an error payload.
  dashboard.applyExtraSuccess(ex, 'player', { snapshotId: 101, mainPlayer: { unitId: 7, life: 444 } }, ctxA2, 2060);
  dashboard.applyExtraError(ex, 'player', { status: 500, code: 'encode_error' }, ctxA2, 2070);
  assert.equal(ex.player.mainPlayer.life, 444);

  // Lobby transition: mainPlayer null clears extras and resolveCharacter stays null.
  const lobby = { snapshotId: 102, mainPlayer: null };
  const ctxLobby = dashboard.syncExtrasSnapshot(ex, lobby, 3000);
  assert.equal(ex.player, null);
  assert.equal(dashboard.resolveCharacter(lobby, ex).unit, null);

  // New character with fresh extras: late old-character player payload rejected by identity even without generation mismatch.
  const charB = { snapshotId: 103, mainPlayer: { unitId: 8, name: 'Bravo', life: 700 } };
  dashboard.syncExtrasSnapshot(ex, charB, 4000);
  dashboard.applyExtraSuccess(ex, 'player', { snapshotId: 103, mainPlayer: { unitId: 8, name: 'Bravo', life: 750 } }, { generation: ex.generation }, 4010);
  assert.equal(dashboard.applyExtraSuccess(ex, 'player', { snapshotId: 103, mainPlayer: { unitId: 7, name: 'Alpha', life: 1 } }, { generation: ex.generation }, 4020), false);
  assert.equal(dashboard.resolveCharacter(charB, ex).unit.life, 750);

  // 503 snapshot_unavailable from extras endpoint clears cached data.
  assert.equal(dashboard.applyExtraError(ex, 'player', { status: 503, code: 'snapshot_unavailable' }, { generation: ex.generation }, 4030), true);
  assert.equal(ex.player, null);
  assert.equal(typeof ctxLobby, 'object');
});

test('startApp integration: extras track snapshot, clear on 404 and never render in lobby', async () => {
  function makeNode(tag) {
    return {
      tag: tag || 'div', className: '', textContent: '', value: '', checked: false,
      children: [], attrs: {}, handlers: {},
      appendChild(c) { this.children.push(c); return c; },
      replaceChildren(...cs) { this.children = cs; },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      addEventListener(type, fn) { (this.handlers[type] = this.handlers[type] || []).push(fn); }
    };
  }
  function textOf(n) {
    if (!n) return '';
    return String(n.textContent || '') + (n.children || []).map(textOf).join(' ');
  }
  const byId = new Map();
  const timers = new Map();
  let nextTimerId = 1;
  const sources = [];
  class FakeES {
    constructor(url) { this.url = url; this.readyState = 0; this.listeners = {}; sources.push(this); }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    close() { this.readyState = 2; }
    emitSnapshot(snap) { if (this.listeners.snapshot) this.listeners.snapshot({ data: JSON.stringify(snap) }); }
  }

  const db = {
    health: { ok: true, status: 200, body: { attached: true, stale: false } },
    snapshot: { ok: true, status: 200, body: { snapshotId: 1, stale: false, mainPlayer: { unitId: 7, name: 'Alpha', life: 400, statValues: { strength: 20 } }, units: [], warnings: [] } },
    sessions: { ok: true, status: 200, body: { sessions: [], stale: false } },
    player: { ok: true, status: 200, body: { snapshotId: 1, mainPlayer: { unitId: 7, name: 'Alpha', life: 420 } } },
    stats: { ok: true, status: 200, body: { snapshotId: 1, statValues: { strength: 50 } } },
    skills: { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } }
  };
  function routeOf(path) {
    if (path.startsWith('/health')) return 'health';
    if (path.startsWith('/api/v1/sessions')) return 'sessions';
    if (path.startsWith('/api/v1/snapshot')) return 'snapshot';
    if (path.startsWith('/api/v1/player/stats')) return 'stats';
    if (path.startsWith('/api/v1/player/skills')) return 'skills';
    if (path.startsWith('/api/v1/player')) return 'player';
    throw new Error('unexpected fetch ' + path);
  }
  const win = {
    document: {
      getElementById(id) { if (!byId.has(id)) byId.set(id, makeNode()); return byId.get(id); },
      createElement(t) { return makeNode(t); },
      createDocumentFragment() { return makeNode('fragment'); },
      addEventListener() {},
      visibilityState: 'visible'
    },
    fetch(path) {
      const cfg = db[routeOf(path)];
      return Promise.resolve({ ok: cfg.ok, status: cfg.status, text: () => Promise.resolve(JSON.stringify(cfg.body)) });
    },
    AbortController,
    EventSource: FakeES,
    setTimeout(fn, ms) { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval() { return 0; },
    clearInterval() {}
  };
  const settle = async () => { for (let i = 0; i < 8; i++) await new Promise((r) => setImmediate(r)); };
  const runPoll = async () => {
    for (const [id, t] of Array.from(timers.entries())) {
      if (t.ms === dashboard.TIMING.pollMs || t.ms === dashboard.TIMING.ssePollMs || t.ms === 100) {
        timers.delete(id);
        await t.fn();
      }
    }
    await settle();
  };
  const clickRefresh = async () => {
    for (const fn of (byId.get('btn-refresh').handlers.click || [])) fn();
    await settle();
  };

  dashboard.startApp(win);
  await settle();
  const sourceEl = byId.get('char-source');
  const bodyEl = byId.get('char-body');
  assert.match(sourceEl.textContent, /\/player\/stats/);
  assert.equal(db.skills.ok, false);

  // SSE pushes a newer snapshot: extras from snapshot 1 must not merge or linger in source.
  sources[0].emitSnapshot({ snapshotId: 2, stale: false, mainPlayer: { unitId: 7, name: 'Alpha', life: 401, statValues: { strength: 21 } }, units: [], warnings: [] });
  assert.equal(sourceEl.textContent, 'source: snapshot.mainPlayer');

  // Next poll returns 200 extras stamped with old snapshot 1 plus 404 player/stats: still ignored.
  await runPoll();
  assert.equal(sourceEl.textContent, 'source: snapshot.mainPlayer');

  // Now matching-snapshot stats arrive and merge, then a 404 on refresh clears them.
  db.stats = { ok: true, status: 200, body: { snapshotId: 2, statValues: { strength: 60 } } };
  db.player = { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } };
  await clickRefresh();
  assert.equal(sourceEl.textContent, 'source: snapshot.mainPlayer + /player/stats');

  db.stats = { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } };
  await clickRefresh();
  assert.equal(sourceEl.textContent, 'source: snapshot.mainPlayer');

  // Lobby transition: mainPlayer null -> UI shows no character even if stale player extras respond 200.
  db.player = { ok: true, status: 200, body: { snapshotId: 2, mainPlayer: { unitId: 99, name: 'Ghost', life: 100 } } };
  db.stats = { ok: true, status: 200, body: { snapshotId: 2, statValues: { strength: 999 } } };
  sources[0].emitSnapshot({ snapshotId: 3, stale: false, mainPlayer: null, units: [], warnings: [] });
  assert.equal(sourceEl.textContent, 'source: no data');
  await clickRefresh();
  assert.equal(sourceEl.textContent, 'source: no data');
  assert.match(textOf(bodyEl), /mainPlayer = null/);
});

test('sessionSummaries normalizes game, lobby and malformed sessions safely', () => {
  const rows = dashboard.sessionSummaries([
    {
      processId: 1111, build: '3.4.95041', fileVersion: '3.4.95041', primary: true,
      snapshot: {
        mainPlayer: { name: 'PaladinOne', area: 1, areaName: 'Rogue Encampment', life: 450, maxLife: 500 },
        warnings: ['w1', 'w2']
      }
    },
    {
      processId: 2222, build: '3.4.95032', primary: false,
      snapshot: { mainPlayer: null, warnings: ['lobby warn'] }
    },
    {
      processId: 3333, build: '3.4.95041', primary: false,
      snapshot: { mainPlayer: { unitId: 42, name: '<img src=x onerror=alert(1)>', area: 40, life: 10 }, warnings: 'not-array' }
    },
    null
  ]);
  assert.equal(rows.length, 3);
  assert.equal(rows[0].processId, 1111);
  assert.equal(rows[0].build, '3.4.95041');
  assert.equal(rows[0].primary, true);
  assert.equal(rows[0].character, 'PaladinOne');
  assert.match(rows[0].area, /Rogue Encampment/);
  assert.match(rows[0].lifeText, /450/);
  assert.match(rows[0].lifeText, /500/);
  assert.equal(rows[0].warningCount, 2);

  assert.equal(rows[1].inLobby, true);
  assert.match(rows[1].character, /Lobby/i);
  assert.equal(rows[1].warningCount, 1);

  assert.equal(rows[2].character, '<img src=x onerror=alert(1)>');
  assert.equal(rows[2].warningCount, 0);
  assert.deepEqual(dashboard.sessionSummaries(null), []);
  assert.deepEqual(dashboard.sessionSummaries('bad'), []);
});

test('startApp sessions panel polls /api/v1/sessions, renders safely via textContent, and clears on 503', async () => {
  function makeNode(tag) {
    return {
      tag: tag || 'div', className: '', textContent: '', value: '', checked: false,
      children: [], attrs: {}, handlers: {},
      appendChild(c) { this.children.push(c); return c; },
      replaceChildren(...cs) { this.children = cs; },
      setAttribute(k, v) { this.attrs[k] = String(v); },
      addEventListener(type, fn) { (this.handlers[type] = this.handlers[type] || []).push(fn); }
    };
  }
  function textOf(n) {
    if (!n) return '';
    return String(n.textContent || '') + (n.children || []).map(textOf).join(' ');
  }
  function tagsOf(n, acc) {
    acc = acc || [];
    if (!n) return acc;
    acc.push(n.tag);
    for (const c of (n.children || [])) tagsOf(c, acc);
    return acc;
  }
  const byId = new Map();
  const timers = new Map();
  let nextTimerId = 1;
  class FakeES {
    constructor() { this.readyState = 0; this.listeners = {}; }
    addEventListener(type, fn) { this.listeners[type] = fn; }
    close() { this.readyState = 2; }
  }

  const sessionPayload = {
    stale: false,
    sessions: [
      {
        processId: 4242, build: '3.4.95041', primary: true,
        snapshot: {
          mainPlayer: { name: '<script>evil</script>', areaName: 'Blood Moor', area: 2, life: 320, maxLife: 400 },
          warnings: ['warn-a']
        }
      },
      {
        processId: 4343, build: '3.4.95032', primary: false,
        snapshot: { mainPlayer: null, warnings: [] }
      }
    ]
  };
  const db = {
    health: { ok: true, status: 200, body: { attached: true, stale: false } },
    snapshot: { ok: true, status: 200, body: { snapshotId: 1, stale: false, mainPlayer: null, units: [], warnings: [] } },
    sessions: { ok: true, status: 200, body: sessionPayload },
    player: { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } },
    stats: { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } },
    skills: { ok: false, status: 404, body: { error: { code: 'player_not_found', message: 'none' } } }
  };
  function routeOf(path) {
    if (path.startsWith('/health')) return 'health';
    if (path.startsWith('/api/v1/sessions')) return 'sessions';
    if (path.startsWith('/api/v1/snapshot')) return 'snapshot';
    if (path.startsWith('/api/v1/player/stats')) return 'stats';
    if (path.startsWith('/api/v1/player/skills')) return 'skills';
    if (path.startsWith('/api/v1/player')) return 'player';
    throw new Error('unexpected fetch ' + path);
  }
  const win = {
    document: {
      getElementById(id) { if (!byId.has(id)) byId.set(id, makeNode()); return byId.get(id); },
      createElement(t) { return makeNode(t); },
      createDocumentFragment() { return makeNode('fragment'); },
      addEventListener() {},
      visibilityState: 'visible'
    },
    fetch(path) {
      const cfg = db[routeOf(path)];
      return Promise.resolve({ ok: cfg.ok, status: cfg.status, text: () => Promise.resolve(JSON.stringify(cfg.body)) });
    },
    AbortController,
    EventSource: FakeES,
    setTimeout(fn, ms) { const id = nextTimerId++; timers.set(id, { fn, ms }); return id; },
    clearTimeout(id) { timers.delete(id); },
    setInterval() { return 0; },
    clearInterval() {}
  };
  const settle = async () => { for (let i = 0; i < 8; i++) await new Promise((r) => setImmediate(r)); };

  dashboard.startApp(win);
  await settle();

  const bodyEl = byId.get('sessions-body');
  assert.ok(bodyEl, 'sessions-body element must be referenced by startApp');
  const rendered = textOf(bodyEl);
  assert.ok(rendered.includes('4242') && rendered.includes('4343'), 'PIDs rendered: ' + rendered);
  assert.ok(rendered.includes('3.4.95041') && rendered.includes('3.4.95032'), 'builds rendered');
  assert.ok(rendered.includes('Blood Moor'), 'area rendered');
  assert.ok(/320/.test(rendered) && /400/.test(rendered), 'life/maxLife rendered');
  assert.ok(rendered.includes('<script>evil</script>'), 'game string rendered literally as text');
  assert.ok(!tagsOf(bodyEl).includes('script') && !tagsOf(bodyEl).includes('img'), 'no elements parsed from game strings');
  assert.ok(/Lobby/i.test(rendered), 'lobby state rendered for mainPlayer null');
  assert.match(textOf(byId.get('sessions-count')), /2/);

  db.sessions = { ok: false, status: 503, body: { error: { code: 'sessions_unavailable', message: 'no sessions' } } };
  for (const fn of (byId.get('btn-refresh').handlers.click || [])) fn();
  await settle();
  const after503 = textOf(byId.get('sessions-body'));
  assert.ok(!after503.includes('Blood Moor') && !after503.includes('4242'), 'stale sessions must be cleared on 503: ' + after503);
  assert.match(after503, /503|unavailable|No sessions/i);
  assert.equal(textOf(byId.get('sessions-count')), '0');
});
