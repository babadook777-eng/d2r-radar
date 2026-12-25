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
  assert.equal(base.items[1].label, 'Монстр #10');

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
  assert.equal(mixed.items[1].label, 'Эффект #4');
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

test('computeStatusModel exposes attach, stale, degraded and unavailable states in Russian', () => {
  const fresh = dashboard.computeStatusModel({ health: { attached: true, stale: false }, snapshot: { stale: false } });
  assert.equal(fresh.staleText, 'Данные: свежие');
  const stale = dashboard.computeStatusModel({ health: { attached: false, stale: true }, snapshot: { stale: true } });
  assert.match(stale.staleText, /устарели/);
  const unavail = dashboard.computeStatusModel({ health: { attached: false, stale: true }, snapshotUnavailable: true });
  assert.match(unavail.note, /503/);
  const failed = dashboard.computeStatusModel({ healthError: 'Сеть недоступна' });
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
