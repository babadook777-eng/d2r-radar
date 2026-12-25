(function (root, factory) {
  'use strict';
  var api = factory();
  if (typeof module === 'object' && module && module.exports) {
    module.exports = api;
  }
  if (root && typeof document !== 'undefined' && typeof root.fetch === 'function') {
    if (document.readyState === 'loading') {
      document.addEventListener('DOMContentLoaded', function () { api.startApp(root); }, { once: true });
    } else {
      api.startApp(root);
    }
  }
})(typeof globalThis !== 'undefined' ? globalThis : this, function () {
  'use strict';

  var API = {
    health: '/health',
    snapshot: '/api/v1/snapshot?types=0,1&limit=1024',
    sessions: '/api/v1/sessions',
    player: '/api/v1/player',
    stats: '/api/v1/player/stats',
    skills: '/api/v1/player/skills',
    events: '/api/v1/events'
  };

  var LIMITS = {
    monsters: 150,
    skills: 80,
    warnings: 64,
    effects: 96,
    allStats: 250
  };

  var TIMING = {
    pollMs: 1500,
    ssePollMs: 5000,
    sseFreshMs: 4500,
    sseReconcileMs: 12000,
    sseMaxRetryMs: 30000,
    extraOkMs: 15000,
    extraMissingMs: 3000,
    extraUnsupportedMs: 60000,
    extraErrorMs: 20000,
    fetchTimeoutMs: 6000,
    healthTimeoutMs: 4500
  };

  var CLASS_NAMES = {
    0: 'Amazon',
    1: 'Sorceress',
    2: 'Necromancer',
    3: 'Paladin',
    4: 'Barbarian',
    5: 'Druid',
    6: 'Assassin'
  };

  var CORE_ATTRS = [
    { key: 'strength', label: 'Strength' },
    { key: 'dexterity', label: 'Dexterity' },
    { key: 'vitality', label: 'Vitality' },
    { key: 'energy', label: 'Energy' }
  ];

  var RESISTS = [
    { key: 'fireResist', label: 'Fire' },
    { key: 'coldResist', label: 'Cold' },
    { key: 'lightningResist', label: 'Lightning' },
    { key: 'poisonResist', label: 'Poison' },
    { key: 'magicResist', label: 'Magic', optional: true }
  ];

  var USEFUL_STATS = [
    { key: 'defense', label: 'Defense' },
    { key: 'attackRating', label: 'Attack Rating' },
    { key: 'chanceToBlock', label: 'Chance to Block', suffix: '%' },
    { key: 'fasterCastRate', label: 'Faster Cast Rate', suffix: '%' },
    { key: 'increasedAttackSpeed', label: 'Attack Speed', suffix: '%' },
    { key: 'fasterRunWalk', label: 'Run/Walk Speed', suffix: '%' },
    { key: 'fasterHitRecovery', label: 'Hit Recovery', suffix: '%' },
    { key: 'fasterBlockRate', label: 'Block Rate', suffix: '%' },
    { key: 'magicFind', label: 'Magic Find', suffix: '%' },
    { key: 'goldFind', label: 'Gold Find', suffix: '%' },
    { key: 'lifeSteal', label: 'Life Steal', suffix: '%' },
    { key: 'manaSteal', label: 'Mana Steal', suffix: '%' },
    { key: 'statPoints', label: 'Stat Points' },
    { key: 'skillPoints', label: 'Skill Points' },
    { key: 'gold', label: 'Gold in Inventory' }
  ];

  function isObj(v) {
    return v !== null && typeof v === 'object' && !Array.isArray(v);
  }

  function num(v) {
    return typeof v === 'number' && Number.isFinite(v) ? v : null;
  }

  function intOrNull(v) {
    var n = num(v);
    return n === null ? null : Math.trunc(n);
  }

  function pad2(n) {
    return (n < 10 ? '0' : '') + String(n);
  }

  function formatNumber(v) {
    if (typeof v !== 'number' || !Number.isFinite(v)) return '—';
    var neg = v < 0;
    var s = String(Math.abs(Math.trunc(v)));
    var out = '';
    while (s.length > 3) {
      out = ' ' + s.slice(-3) + out;
      s = s.slice(0, -3);
    }
    return (neg ? '-' : '') + s + out;
  }

  function formatTime(value) {
    if (value === null || value === undefined || value === '') return '—';
    var d = value instanceof Date ? value : new Date(value);
    if (isNaN(d.getTime())) return '—';
    return pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }

  function formatAge(ms) {
    if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return '';
    var sec = Math.floor(ms / 1000);
    if (sec < 2) return '(just now)';
    if (sec < 60) return '(' + sec + 's ago)';
    var min = Math.floor(sec / 60);
    if (min < 60) return '(' + min + 'm ' + (sec % 60) + 's ago)';
    return '(' + Math.floor(min / 60) + 'h ' + (min % 60) + 'm ago)';
  }

  function vitalRatio(cur, max) {
    var c = num(cur);
    var m = num(max);
    if (c === null || m === null || m <= 0) return null;
    var r = c / m;
    if (r < 0) r = 0;
    if (r > 1) r = 1;
    return r;
  }

  function computeDistance(unit, main) {
    if (!isObj(unit) || !isObj(main)) return null;
    var mx = num(main.x);
    var my = num(main.y);
    var ux = num(unit.x);
    var uy = num(unit.y);
    if (mx === null || my === null || ux === null || uy === null) return null;
    if (mx === 0 && my === 0) return null;
    return Math.round(Math.sqrt((ux - mx) * (ux - mx) + (uy - my) * (uy - my)) * 10) / 10;
  }

  function monsterLabel(unit) {
    if (isObj(unit) && typeof unit.name === 'string' && unit.name.trim() !== '') return unit.name.trim();
    if (isObj(unit) && unit.txtFileNo !== undefined && unit.txtFileNo !== null) return 'Monster #' + String(unit.txtFileNo);
    if (isObj(unit) && unit.unitId !== undefined) return 'Monster #' + String(unit.unitId);
    return 'Monster';
  }

  function selectMonsters(units, main, opts) {
    var o = opts || {};
    var list = Array.isArray(units) ? units : [];
    var hideCorpses = o.hideCorpses !== false;
    var maxDist = o.maxDistance === null || o.maxDistance === undefined || o.maxDistance === '' || o.maxDistance === 'all'
      ? null : Number(o.maxDistance);
    var q = typeof o.query === 'string' ? o.query.trim().toLowerCase() : '';
    var sort = o.sort || 'distance';
    var hiddenCorpses = 0;
    var out = [];

    for (var i = 0; i < list.length; i++) {
      var u = list[i];
      if (!isObj(u) || u.unitType !== 1) continue;
      if (u.isCorpse && hideCorpses) {
        hiddenCorpses++;
        continue;
      }
      var dist = computeDistance(u, main);
      if (maxDist !== null && Number.isFinite(maxDist)) {
        if (dist === null || dist > maxDist) continue;
      }
      if (q) {
        var label = monsterLabel(u).toLowerCase();
        var hay = label + ' ' + String(u.txtFileNo === undefined ? '' : u.txtFileNo) + ' ' + String(u.unitId === undefined ? '' : u.unitId);
        if (hay.toLowerCase().indexOf(q) === -1) continue;
      }
      out.push({ unit: u, distance: dist, label: monsterLabel(u) });
    }

    out.sort(function (a, b) {
      if (sort === 'level') {
        var la = num(a.unit.level) || 0;
        var lb = num(b.unit.level) || 0;
        if (lb !== la) return lb - la;
      } else if (sort === 'id') {
        var ia = num(a.unit.unitId) || 0;
        var ib = num(b.unit.unitId) || 0;
        if (ia !== ib) return ia - ib;
      } else {
        var da = a.distance === null ? Infinity : a.distance;
        var db = b.distance === null ? Infinity : b.distance;
        if (da !== db) return da - db;
      }
      var ua = num(a.unit.unitId) || 0;
      var ub = num(b.unit.unitId) || 0;
      return ua - ub;
    });

    return { items: out, hiddenCorpses: hiddenCorpses };
  }

  function normalizeSkills(source) {
    var arr = null;
    if (Array.isArray(source)) {
      arr = source;
    } else if (isObj(source)) {
      if (Array.isArray(source.skillList)) arr = source.skillList;
      else if (Array.isArray(source.skills)) arr = source.skills;
      else if (isObj(source.skills)) arr = Object.keys(source.skills).map(function (k) { return source.skills[k]; });
      else if (isObj(source.data)) return normalizeSkills(source.data);
      else if (isObj(source.skills) || Array.isArray(source.skillList)) arr = [];
      else return null;
    }
    if (!arr) return null;

    var seen = {};
    var out = [];
    for (var i = 0; i < arr.length; i++) {
      var s = arr[i];
      if (!isObj(s)) continue;
      var id = num(s.id);
      if (id === null) continue;
      id = Math.trunc(id);
      if (seen[id]) continue;
      seen[id] = true;
      out.push({
        id: id,
        name: typeof s.name === 'string' && s.name.trim() !== '' ? s.name : 'skill_' + id,
        level: num(s.level) === null ? 0 : num(s.level),
        quantity: num(s.quantity) === null ? 0 : num(s.quantity),
        charges: num(s.charges) === null ? 0 : num(s.charges)
      });
    }
    out.sort(function (a, b) { return a.id - b.id; });
    return out;
  }

  function selectSkills(skillList, opts) {
    var o = opts || {};
    var list = Array.isArray(skillList) ? skillList : [];
    var q = typeof o.query === 'string' ? o.query.trim().toLowerCase() : '';
    var sort = o.sort || 'level';
    var nonzero = o.nonzeroOnly === true;
    var out = [];
    for (var i = 0; i < list.length; i++) {
      var s = list[i];
      if (!s) continue;
      if (nonzero && !(s.level > 0)) continue;
      if (q && s.name.toLowerCase().indexOf(q) === -1 && String(s.id).indexOf(q) === -1) continue;
      out.push(s);
    }
    out.sort(function (a, b) {
      if (sort === 'id') return a.id - b.id;
      if (b.level !== a.level) return b.level - a.level;
      return a.id - b.id;
    });
    return out;
  }

  function unwrapUnit(payload) {
    if (!isObj(payload)) return null;
    if (isObj(payload.unit)) return payload.unit;
    if (isObj(payload.player)) return payload.player;
    if (isObj(payload.mainPlayer)) return payload.mainPlayer;
    if (isObj(payload.data)) {
      var nested = unwrapUnit(payload.data);
      if (nested) return nested;
    }
    if ('unitType' in payload || 'statValues' in payload || 'stats' in payload || 'life' in payload || 'level' in payload) {
      return payload;
    }
    return null;
  }

  function extractUnitExtras(payload) {
    var u = unwrapUnit(payload);
    if (u) return u;
    if (isObj(payload)) return payload;
    return null;
  }

  function mergeUnitInto(target, src, includeVitals) {
    if (!isObj(src)) return target;
    var scalarKeys = [
      'unitType', 'txtFileNo', 'unitId', 'mode', 'name', 'class', 'x', 'y', 'area',
      'isCorpse', 'isMain', 'level', 'experience', 'areaName', 'className', 'stateList', 'stateIds'
    ];
    for (var i = 0; i < scalarKeys.length; i++) {
      var k = scalarKeys[i];
      if (src[k] !== undefined && src[k] !== null) target[k] = src[k];
    }
    if (includeVitals) {
      var vKeys = ['life', 'maxLife', 'mana', 'maxMana', 'stamina', 'maxStamina'];
      for (var j = 0; j < vKeys.length; j++) {
        if (num(src[vKeys[j]]) !== null) target[vKeys[j]] = src[vKeys[j]];
      }
    }
    if (Array.isArray(src.stats) && src.stats.length > 0) target.stats = src.stats;
    if (isObj(src.statValues)) {
      target.statValues = Object.assign({}, isObj(target.statValues) ? target.statValues : {}, src.statValues);
    }
    return target;
  }

  function characterKey(unit) {
    if (!isObj(unit)) return null;
    var id = num(unit.unitId);
    if (id !== null) return 'id:' + id;
    if (typeof unit.name === 'string' && unit.name !== '') {
      return 'name:' + unit.name + ':' + (num(unit.class) !== null ? num(unit.class) : '');
    }
    return null;
  }

  function createExtrasState() {
    return {
      player: null,
      stats: null,
      skills: null,
      supported: { player: true, stats: true, skills: true },
      nextTry: { player: 0, stats: 0, skills: 0 },
      generation: 0,
      snapshotId: null,
      charKey: null
    };
  }

  function resetExtrasData(ex, resetNextTry) {
    ex.player = null;
    ex.stats = null;
    ex.skills = null;
    ex.generation++;
    if (resetNextTry) {
      ex.nextTry.player = 0;
      ex.nextTry.stats = 0;
      ex.nextTry.skills = 0;
    }
  }

  function extrasContext(ex) {
    return { generation: ex.generation };
  }

  function syncExtrasSnapshot(ex, snapshot, now) {
    if (!ex || typeof ex !== 'object') return { generation: 0 };
    var snapId = isObj(snapshot) ? num(snapshot.snapshotId) : null;
    var main = isObj(snapshot) && isObj(snapshot.mainPlayer) ? snapshot.mainPlayer : null;
    var ck = characterKey(main);
    if (ex.snapshotId !== snapId || ex.charKey !== ck || !main) {
      var hadAny = ex.player !== null || ex.stats !== null || ex.skills !== null || ex.snapshotId !== snapId || ex.charKey !== ck;
      ex.snapshotId = snapId;
      ex.charKey = ck;
      if (hadAny) resetExtrasData(ex, true);
    }
    return extrasContext(ex);
  }

  function applyExtraSuccess(ex, key, data, context, now) {
    if (!ex || !(key in ex.supported) || !isObj(data)) return false;
    if (!context || context.generation !== ex.generation) return false;
    var ts = num(now);
    if (ts === null) ts = Date.now();
    var dataSnapId = num(data.snapshotId);
    if (ex.snapshotId !== null && dataSnapId !== null && dataSnapId !== ex.snapshotId) {
      ex.nextTry[key] = ts; // fetch fresh data on the next cycle
      return false;
    }
    if (key === 'player' && ex.charKey !== null) {
      var uk = characterKey(unwrapUnit(data));
      if (uk !== null && uk !== ex.charKey) return false;
    }
    ex[key] = data;
    ex.supported[key] = true;
    ex.nextTry[key] = ts + TIMING.extraOkMs;
    return true;
  }

  function applyExtraError(ex, key, err, context, now) {
    if (!ex || !(key in ex.supported)) return false;
    if (!context || context.generation !== ex.generation) return false;
    var ts = num(now);
    if (ts === null) ts = Date.now();
    var status = err && err.status;
    var code = err && err.code;
    if (status === 404) {
      // 404 from /player* means player_not_found (e.g. lobby), not an unsupported route.
      ex[key] = null;
      ex.supported[key] = true;
      ex.nextTry[key] = ts + TIMING.extraMissingMs;
      return true;
    }
    if (status === 405 || status === 501) {
      ex[key] = null;
      ex.supported[key] = false;
      ex.nextTry[key] = ts + TIMING.extraUnsupportedMs;
      return true;
    }
    if (status === 503 || code === 'snapshot_unavailable') {
      ex[key] = null;
    }
    ex.nextTry[key] = ts + TIMING.extraErrorMs;
    return true;
  }

  function extraMatchesBase(snapshot, base, payload, checkCharacter) {
    if (!isObj(payload) || !isObj(base)) return false;
    var sSnap = num(snapshot.snapshotId);
    var pSnap = num(payload.snapshotId);
    if (sSnap !== null && pSnap !== null && pSnap !== sSnap) return false;
    if (checkCharacter) {
      var u = unwrapUnit(payload);
      if (u) {
        var bId = num(base.unitId);
        var uId = num(u.unitId);
        if (bId !== null && uId !== null && bId !== uId) return false;
        if ((bId === null || uId === null) && base.name && u.name && base.name !== u.name) return false;
      }
    }
    return true;
  }

  function resolveCharacter(snapshot, extras) {
    var e = extras || {};
    var base = isObj(snapshot) && isObj(snapshot.mainPlayer) ? snapshot.mainPlayer : null;
    if (!base) return { unit: null, source: 'no data' };

    var playerPayload = extraMatchesBase(snapshot, base, e.player, true) ? e.player : null;
    var statsPayload = extraMatchesBase(snapshot, base, e.stats, false) ? e.stats : null;
    var skillsPayload = (e.skills !== undefined && e.skills !== null && extraMatchesBase(snapshot, base, e.skills, false)) ? e.skills : null;

    var playerSrc = playerPayload ? extractUnitExtras(playerPayload) : null;
    var unit = Object.assign({}, base);
    var sources = [];
    if (base) sources.push('snapshot.mainPlayer');
    if (playerSrc) {
      mergeUnitInto(unit, playerSrc, true);
      sources.push('/player');
    }
    if (statsPayload) {
      var stSrc = extractUnitExtras(statsPayload);
      if (stSrc) {
        mergeUnitInto(unit, stSrc, true);
        sources.push('/player/stats');
      }
    }
    if (skillsPayload !== null) {
      var sk = normalizeSkills(skillsPayload);
      if (sk !== null) {
        unit.skillList = sk;
        sources.push('/player/skills');
      }
    } else if (!Array.isArray(unit.skillList)) {
      unit.skillList = normalizeSkills(unit) || [];
    }
    if (!Array.isArray(unit.skillList)) unit.skillList = normalizeSkills(unit) || [];
    return { unit: unit, source: sources.join(' + ') || 'snapshot' };
  }

  function normalizeStateList(unit) {
    if (!isObj(unit) || !Array.isArray(unit.stateList)) {
      return { available: false, items: [] };
    }
    var out = [];
    for (var i = 0; i < unit.stateList.length && out.length < LIMITS.effects; i++) {
      var raw = unit.stateList[i];
      if (raw === null || raw === undefined) continue;
      if (typeof raw === 'string') {
        if (raw.trim() !== '') out.push({ key: 's' + i, label: raw, detail: '' });
      } else if (typeof raw === 'number' && Number.isFinite(raw)) {
        out.push({ key: 'n' + i, label: 'Effect #' + Math.trunc(raw), detail: '' });
      } else if (isObj(raw)) {
        var id = num(raw.id) !== null ? num(raw.id) : num(raw.stateId);
        var name = '';
        var names = ['name', 'label', 'stateName', 'title'];
        for (var j = 0; j < names.length; j++) {
          if (typeof raw[names[j]] === 'string' && raw[names[j]].trim() !== '') {
            name = raw[names[j]].trim();
            break;
          }
        }
        var label = name || (id !== null ? 'Effect #' + Math.trunc(id) : 'Effect');
        var parts = [];
        if (name && id !== null) parts.push('id ' + Math.trunc(id));
        if (num(raw.level) !== null) parts.push('lvl ' + Math.trunc(raw.level));
        else if (num(raw.duration) !== null) parts.push('duration ' + raw.duration);
        out.push({ key: 'o' + i, label: label, detail: parts.join(' · ') });
      }
    }
    return { available: true, items: out };
  }

  function statValue(unit, key) {
    if (isObj(unit) && isObj(unit.statValues) && num(unit.statValues[key]) !== null) {
      return unit.statValues[key];
    }
    return null;
  }

  function selectUsefulStats(unit) {
    var out = [];
    for (var i = 0; i < USEFUL_STATS.length; i++) {
      var def = USEFUL_STATS[i];
      var v = statValue(unit, def.key);
      if (v !== null) out.push({ key: def.key, label: def.label, text: formatNumber(v) + (def.suffix || ''), raw: v });
    }
    return out;
  }

  function sessionSummaries(sessions) {
    if (!Array.isArray(sessions)) return [];
    var out = [];
    for (var i = 0; i < sessions.length; i++) {
      var s = sessions[i];
      if (!isObj(s)) continue;
      var snap = isObj(s.snapshot) ? s.snapshot : {};
      var main = isObj(snap.mainPlayer) ? snap.mainPlayer : null;
      var pid = num(s.processId);
      var build = typeof s.build === 'string' && s.build.trim() !== ''
        ? s.build
        : (typeof snap.build === 'string' && snap.build !== '' ? snap.build : '—');
      var character = 'Lobby';
      var area = '—';
      var lifeText = '—';
      if (main) {
        if (typeof main.name === 'string' && main.name.trim() !== '') character = main.name;
        else if (num(main.unitId) !== null) character = 'Player #' + String(Math.trunc(main.unitId));
        else character = 'Character';
        if (typeof main.areaName === 'string' && main.areaName.trim() !== '') area = main.areaName;
        else if (num(main.area) !== null && main.area > 0) area = 'Area ' + String(Math.trunc(main.area));
        if (num(main.life) !== null && num(main.maxLife) !== null) {
          lifeText = formatNumber(main.life) + ' / ' + formatNumber(main.maxLife);
        } else if (num(main.life) !== null) {
          lifeText = formatNumber(main.life);
        }
      }
      out.push({
        processId: pid === null ? null : Math.trunc(pid),
        pidText: pid === null ? '—' : String(Math.trunc(pid)),
        build: build,
        primary: s.primary === true,
        inLobby: !main,
        character: character,
        area: area,
        lifeText: lifeText,
        warningCount: Array.isArray(snap.warnings) ? snap.warnings.length : 0
      });
    }
    return out;
  }

  function parseSnapshotEvent(raw) {
    var data = raw;
    if (typeof raw === 'string') {
      try { data = JSON.parse(raw); } catch (err) { return null; }
    }
    if (!isObj(data)) return null;
    if (isObj(data.snapshot)) return data.snapshot;
    if (isObj(data.data) && (Array.isArray(data.data.units) || 'mainPlayer' in data.data)) return data.data;
    if (Array.isArray(data.units) || 'mainPlayer' in data || isObj(data.client)) return data;
    return null;
  }

  function computeStatusModel(input) {
    var s = input || {};
    var health = s.health || null;
    var snapshot = s.snapshot || null;
    var apiDown = !!s.healthError && !health && !snapshot;
    var stale = !!( (health && health.stale) || (snapshot && snapshot.stale) );
    var attached = health ? health.attached === true : null;

    if (!snapshot && s.snapshotUnavailable) {
      return {
        apiTone: s.healthError ? 'bad' : 'warn',
        apiText: s.healthError ? 'API: no response' : 'API: available',
        attachText: attached ? 'Attach: attached' : 'Attach: waiting',
        attachTone: attached ? 'warn' : 'bad',
        staleText: 'Data: no snapshot',
        staleTone: 'warn',
        note: 'Snapshot not created yet (HTTP 503 snapshot_unavailable): wait for the first successful game read.'
      };
    }

    if (s.healthError || s.snapshotError) {
      return {
        apiTone: 'bad',
        apiText: 'API: request failed',
        attachText: attached === null ? 'Attach: unknown' : (attached ? 'Attach: attached' : 'Attach: none'),
        attachTone: attached ? 'warn' : 'bad',
        staleText: snapshot ? 'Data: archived / stale' : 'Data: unavailable',
        staleTone: 'warn',
        note: s.healthError || s.snapshotError
      };
    }

    if (apiDown) {
      return {
        apiTone: 'bad', apiText: 'API: no response',
        attachText: 'Attach: —', attachTone: 'muted',
        staleText: 'Data: —', staleTone: 'muted', note: 'HTTP API is not responding.'
      };
    }

    if (snapshot) {
      if (stale || attached === false) {
        return {
          apiTone: 'ok', apiText: 'API: available',
          attachText: attached === false ? 'Attach: lost' : 'Attach: attached',
          attachTone: attached === false ? 'bad' : 'ok',
          staleText: 'Data: stale', staleTone: 'warn',
          note: 'Showing stale snapshot from the last successful read. The worker is trying to reconnect.'
        };
      }
      if (attached === null) {
        return {
          apiTone: 'warn', apiText: 'API: snapshot received',
          attachText: 'Attach: /health unavailable', attachTone: 'warn',
          staleText: 'Data: from snapshot', staleTone: 'muted',
          note: 'Snapshot received, but /health status is temporarily unavailable.'
        };
      }
      return {
        apiTone: 'ok', apiText: 'API: available',
        attachText: 'Attach: attached', attachTone: 'ok',
        staleText: 'Data: fresh', staleTone: 'ok',
        note: s.sseFresh ? 'SSE stream /api/v1/events is active.' : 'HTTP polling active; SSE is reconnecting or disconnected.'
      };
    }

    return {
      apiTone: health ? 'ok' : 'muted',
      apiText: health ? 'API: available' : 'API: checking…',
      attachText: attached ? 'Attach: attached' : (attached === false ? 'Attach: none' : 'Attach: —'),
      attachTone: attached ? 'warn' : (attached === false ? 'bad' : 'muted'),
      staleText: 'Data: waiting', staleTone: 'muted',
      note: health && health.status === 'degraded' ? 'Daemon running (degraded); no successful game read yet.' : 'Waiting for first snapshot…'
    };
  }

  function createSingleFlight() {
    var pending = {};
    return {
      run: function (key, fn) {
        if (pending[key]) return pending[key];
        var p = Promise.resolve().then(fn).finally(function () { delete pending[key]; });
        pending[key] = p;
        return p;
      },
      isPending: function (key) { return !!pending[key]; }
    };
  }

  // Browser application wiring ------------------------------------------------

  function startApp(win) {
    var doc = win.document;
    if (win.__d2rDashboardStarted) return;
    win.__d2rDashboardStarted = true;

    var ids = [
      'build-line', 'badge-api', 'badge-attach', 'badge-stale', 'badge-transport',
      'last-update', 'last-update-age', 'captured-at', 'last-success', 'btn-refresh',
      'client-ingame', 'client-ping', 'client-fps', 'snapshot-id', 'client-gfx', 'status-note',
      'client-menus-details', 'client-details-body', 'char-source', 'char-body',
      'warn-count', 'warn-body', 'core-attrs', 'resists', 'useful-stats',
      'sessions-count', 'sessions-body', 'sessions-foot',
      'all-stats-summary', 'all-stats-body', 'effects-count', 'effects-body',
      'skill-query', 'skill-sort', 'skill-nonzero', 'skills-count', 'skills-body', 'skills-foot',
      'mon-hide-corpses', 'mon-radius', 'mon-sort', 'mon-query', 'mon-count', 'mon-body', 'mon-foot'
    ];
    var ui = {};
    for (var i = 0; i < ids.length; i++) ui[ids[i]] = doc.getElementById(ids[i]);

    var state = {
      health: null,
      healthError: '',
      snapshot: null,
      snapshotError: '',
      snapshotUnavailable: false,
      sessions: [],
      sessionsError: '',
      lastUpdateAt: null,
      extras: createExtrasState(),
      lastPollSnapshotAt: 0,
      sseFresh: false,
      transport: {
        sseConnected: false,
        sseState: 'connecting',
        lastSseAt: 0,
        sseHadError: false,
        retryInSec: 0
      },
      filters: {
        skillQuery: '', skillSort: 'level', skillNonzero: false,
        hideCorpses: true, monRadius: 'all', monSort: 'distance', monQuery: ''
      }
    };

    var flight = createSingleFlight();
    var es = null;
    var sseRetryMs = 3000;
    var sseReconnectTimer = null;
    var pollTimer = null;
    var cycleRunning = false;
    var cycleQueued = false;

    function setText(node, text) {
      if (node && node.textContent !== String(text)) node.textContent = String(text);
    }

    function make(tag, className, text) {
      var n = doc.createElement(tag);
      if (className) n.className = className;
      if (text !== undefined && text !== null) n.textContent = String(text);
      return n;
    }

    function setBadge(node, text, tone) {
      setText(node, text);
      node.className = 'badge badge-' + (tone || 'muted');
    }

    function emptyMsg(text) {
      return make('p', 'empty-state', text);
    }

    function fetchJSON(path, timeoutMs) {
      var ctrl = new win.AbortController();
      var timer = win.setTimeout(function () { ctrl.abort(); }, timeoutMs || TIMING.fetchTimeoutMs);
      return win.fetch(path, {
        method: 'GET',
        cache: 'no-store',
        credentials: 'same-origin',
        headers: { Accept: 'application/json' },
        signal: ctrl.signal
      }).then(function (res) {
        return res.text().then(function (bodyText) {
          var parsed = null;
          if (bodyText) {
            try { parsed = JSON.parse(bodyText); } catch (err) { parsed = null; }
          }
          if (!res.ok) {
            var code = parsed && parsed.error && parsed.error.code ? String(parsed.error.code) : '';
            var err = new Error('HTTP ' + res.status + (code ? ' ' + code : ''));
            err.status = res.status;
            err.code = code;
            throw err;
          }
          if (parsed === null || typeof parsed !== 'object') {
            var bad = new Error('Invalid JSON from API');
            bad.status = res.status;
            throw bad;
          }
          return parsed;
        });
      }).catch(function (err) {
        if (err && err.name === 'AbortError') throw new Error('Request timed out');
        if (err instanceof TypeError) throw new Error('Network unavailable or server not responding');
        throw err;
      }).finally(function () {
        win.clearTimeout(timer);
      });
    }

    function applySnapshot(snap, origin) {
      if (!isObj(snap)) return;
      var prevId = state.snapshot && num(state.snapshot.snapshotId);
      var nextId = num(snap.snapshotId);
      if (prevId !== null && nextId !== null && nextId < prevId && origin === 'poll') {
        return; // Do not overwrite a newer SSE snapshot with an older poll response.
      }
      if (!Array.isArray(snap.units)) snap.units = [];
      if (!Array.isArray(snap.warnings)) snap.warnings = [];
      state.snapshot = snap;
      syncExtrasSnapshot(state.extras, snap, Date.now());
      state.snapshotUnavailable = false;
      state.snapshotError = '';
      state.lastUpdateAt = Date.now();
      if (origin === 'sse') {
        state.transport.lastSseAt = Date.now();
        state.transport.sseConnected = true;
        state.transport.sseState = 'open';
        state.transport.sseHadError = false;
        sseRetryMs = 3000;
      } else {
        state.lastPollSnapshotAt = Date.now();
      }
    }

    function fmtErr(err) {
      return err && err.message ? String(err.message) : 'unknown error';
    }

    function pollExtras(force) {
      var now = Date.now();
      var tasks = [
        { key: 'player', path: API.player },
        { key: 'stats', path: API.stats },
        { key: 'skills', path: API.skills }
      ];
      var chain = Promise.resolve();
      tasks.forEach(function (t) {
        chain = chain.then(function () {
          var due = force || now >= state.extras.nextTry[t.key];
          if (!due) return;
          return flight.run('extra:' + t.key, function () {
            var ctx = { generation: state.extras.generation };
            return fetchJSON(t.path, TIMING.fetchTimeoutMs).then(function (data) {
              applyExtraSuccess(state.extras, t.key, data, ctx, Date.now());
            }).catch(function (err) {
              applyExtraError(state.extras, t.key, err, ctx, Date.now());
            });
          });
        });
      });
      return chain;
    }

    function schedulePoll(delay) {
      if (pollTimer) win.clearTimeout(pollTimer);
      pollTimer = win.setTimeout(runCycle, delay);
    }

    function runCycle(forceExtras) {
      if (cycleRunning) {
        cycleQueued = true;
        return Promise.resolve();
      }
      cycleRunning = true;
      var now = Date.now();
      state.sseFresh = state.transport.sseConnected && (now - state.transport.lastSseAt < TIMING.sseFreshMs);
      var wantSnapshot = !state.sseFresh || (now - state.lastPollSnapshotAt > TIMING.sseReconcileMs);

      var healthP = flight.run('health', function () {
        return fetchJSON(API.health, TIMING.healthTimeoutMs).then(function (h) {
          state.health = h;
          state.healthError = '';
        }).catch(function (err) {
          state.healthError = fmtErr(err);
        });
      });

      var snapP = Promise.resolve();
      if (wantSnapshot) {
        snapP = flight.run('snapshot', function () {
          return fetchJSON(API.snapshot, TIMING.fetchTimeoutMs).then(function (snap) {
            applySnapshot(snap, 'poll');
          }).catch(function (err) {
            if (err && (err.status === 503 || err.code === 'snapshot_unavailable')) {
              state.snapshotUnavailable = true;
              syncExtrasSnapshot(state.extras, null, Date.now());
            } else {
              state.snapshotError = fmtErr(err);
            }
          });
        });
      }

      var sessionsP = flight.run('sessions', function () {
        return fetchJSON(API.sessions, TIMING.fetchTimeoutMs).then(function (data) {
          state.sessions = sessionSummaries(isObj(data) ? data.sessions : null);
          state.sessionsError = '';
        }).catch(function (err) {
          if (err && err.status === 503) {
            state.sessions = [];
            state.sessionsError = '';
          } else {
            state.sessionsError = fmtErr(err);
          }
        });
      });

      return Promise.all([healthP, snapP, sessionsP]).then(function () {
        return pollExtras(forceExtras === true);
      }).catch(function () {
        // Handlers above already capture expected errors; never let the loop die.
      }).then(function () {
        cycleRunning = false;
        render();
        var nextDelay = state.sseFresh ? TIMING.ssePollMs : TIMING.pollMs;
        schedulePoll(nextDelay);
        if (cycleQueued) {
          cycleQueued = false;
          schedulePoll(100);
        }
      });
    }

    function scheduleSSEReconnect(reason) {
      if (sseReconnectTimer) win.clearTimeout(sseReconnectTimer);
      state.transport.sseConnected = false;
      state.transport.sseState = 'reconnecting';
      state.transport.sseHadError = true;
      var delaySec = Math.round(sseRetryMs / 1000);
      state.transport.retryInSec = delaySec;
      setText(ui['status-note'], reason + ' Reconnecting SSE in ' + delaySec + 's.');
      sseReconnectTimer = win.setTimeout(function () {
        sseReconnectTimer = null;
        connectSSE();
      }, sseRetryMs);
      sseRetryMs = Math.min(sseRetryMs * 2, TIMING.sseMaxRetryMs);
    }

    function connectSSE() {
      if (typeof win.EventSource !== 'function') {
        state.transport.sseState = 'unsupported';
        state.transport.sseConnected = false;
        state.transport.sseHadError = true;
        return;
      }
      if (sseReconnectTimer) {
        win.clearTimeout(sseReconnectTimer);
        sseReconnectTimer = null;
      }
      if (es) {
        try { es.close(); } catch (err) { /* ignore */ }
      }
      var source = new win.EventSource(API.events);
      es = source;

      source.onopen = function () {
        if (es !== source) return;
        state.transport.sseConnected = true;
        state.transport.sseState = 'open';
        state.transport.retryInSec = 0;
        render();
      };

      var onData = function (ev) {
        if (es !== source) return;
        var snap = parseSnapshotEvent(ev && ev.data);
        if (snap) {
          applySnapshot(snap, 'sse');
          render();
          return;
        }
        if (typeof ev.data === 'string') {
          try {
            var obj = JSON.parse(ev.data);
            if (isObj(obj) && typeof obj.attached === 'boolean' && typeof obj.status === 'string') {
              state.health = obj;
              state.healthError = '';
              renderStatus();
            }
          } catch (ignore) { /* heartbeat or non-JSON frame */ }
        }
      };
      source.addEventListener('snapshot', onData);
      source.onmessage = onData;

      source.onerror = function () {
        if (es !== source) return;
        state.transport.sseConnected = false;
        state.transport.sseHadError = true;
        state.transport.sseState = 'reconnecting';
        // readyState 2 (CLOSED) means native EventSource gave up (e.g. 404/501); 0 keeps retrying itself.
        if (source.readyState === 2) {
          scheduleSSEReconnect('SSE closed by server.');
          render();
        } else {
          renderStatus();
          renderWarnings();
        }
      };
    }

    win.setInterval(function () {
      var now = Date.now();
      state.sseFresh = state.transport.sseConnected && (now - state.transport.lastSseAt < TIMING.sseFreshMs);
      setText(ui['last-update-age'], state.lastUpdateAt ? formatAge(now - state.lastUpdateAt) : '');
      if (!state.transport.sseConnected && es && es.readyState === 2 && !sseReconnectTimer) {
        scheduleSSEReconnect('SSE inactive.');
      }
      renderStatus();
    }, 1000);

    // DOM render helpers ------------------------------------------------------

    function renderStatus() {
      var m = computeStatusModel({
        health: state.health,
        healthError: state.healthError,
        snapshot: state.snapshot,
        snapshotError: state.snapshotError,
        snapshotUnavailable: state.snapshotUnavailable,
        sseFresh: state.sseFresh
      });
      setBadge(ui['badge-api'], m.apiText, m.apiTone);
      setBadge(ui['badge-attach'], m.attachText, m.attachTone);
      setBadge(ui['badge-stale'], m.staleText, m.staleTone);

      var sseLive = state.sseFresh;
      if (sseLive) {
        setBadge(ui['badge-transport'], 'Channel: SSE', 'ok');
      } else if (state.transport.sseHadError || state.transport.sseState === 'reconnecting') {
        setBadge(ui['badge-transport'], 'Channel: HTTP poll (fallback)', 'warn');
      } else {
        setBadge(ui['badge-transport'], 'Channel: polling / connecting SSE', 'muted');
      }

      setText(ui['status-note'], m.note);
      setText(ui['last-update'], state.lastUpdateAt ? formatTime(state.lastUpdateAt) : '—');
      setText(ui['last-update-age'], state.lastUpdateAt ? formatAge(Date.now() - state.lastUpdateAt) : '');
      setText(ui['captured-at'], state.snapshot ? formatTime(state.snapshot.capturedAt) : '—');
      setText(ui['last-success'], state.health && state.health.lastSuccess ? formatTime(state.health.lastSuccess) : '—');

      var fileVer = (state.health && state.health.fileVersion) || '—';
      setText(ui['build-line'], 'Version: ' + fileVer + (state.health && state.health.serviceVersion ? ' · API ' + state.health.serviceVersion : ''));

      var client = state.snapshot && isObj(state.snapshot.client) ? state.snapshot.client : null;
      setText(ui['client-ingame'], client ? (client.inGame ? 'yes' : 'no') : '—');
      setText(ui['client-ping'], client && num(client.ping) !== null ? client.ping + ' ms' : '—');
      setText(ui['client-fps'], client && num(client.fps) !== null ? String(client.fps) : '—');
      setText(ui['snapshot-id'], state.snapshot && num(state.snapshot.snapshotId) !== null ? String(state.snapshot.snapshotId) : '—');
      var gfx = '—';
      if (client && typeof client.legacyGraphics === 'boolean') gfx = client.legacyGraphics ? 'Classic' : 'HD';
      setText(ui['client-gfx'], gfx);

      renderClientDetails(client);
    }

    function renderClientDetails(client) {
      var lines = [];
      if (!client) {
        lines.push('client: no data');
      } else {
        lines.push('inGame: ' + String(client.inGame) + ', expansion: ' + (client.expansion === null || client.expansion === undefined ? '—' : client.expansion));
        if (isObj(client.hover)) {
          lines.push('hover: ' + (client.hover.isHovered ? ('type=' + client.hover.unitType + ', id=' + client.hover.unitId) : 'not hovering'));
        }
        var openMenus = [];
        if (isObj(client.menus)) {
          Object.keys(client.menus).sort().forEach(function (k) {
            if (client.menus[k] === true) openMenus.push(k);
          });
        }
        lines.push('Open UI flags (' + openMenus.length + '): ' + (openMenus.length ? openMenus.join(', ') : 'none'));
      }
      setText(ui['client-details-body'], lines.join('\n'));
    }

    function renderCharacter(unit, source) {
      setText(ui['char-source'], 'source: ' + source);
      if (!unit) {
        var unavailable = state.snapshotUnavailable
          ? 'Character unavailable: snapshot not created yet (snapshot_unavailable).'
          : (state.snapshot ? 'Main player not found in snapshot (mainPlayer = null). The character may be out of game or unselected.' : 'Character data unavailable: waiting for snapshot.');
        ui['char-body'].replaceChildren(emptyMsg(unavailable));
        return;
      }

      var frag = doc.createDocumentFragment();
      var top = make('div', 'char-top');
      var name = unit.name && String(unit.name).trim() !== '' ? String(unit.name) : 'Unnamed';
      top.appendChild(make('span', 'char-name', name));
      var clsText = 'Unknown class';
      if (typeof unit.className === 'string' && unit.className) {
        clsText = unit.className + ' (class ' + String(unit.class === undefined ? '—' : unit.class) + ')';
      } else if (CLASS_NAMES[unit.class]) {
        clsText = CLASS_NAMES[unit.class] + ' (class ' + String(unit.class) + ')';
      }
      top.appendChild(make('span', 'char-meta', clsText + ' · unitId ' + String(unit.unitId === undefined ? '—' : unit.unitId)));
      frag.appendChild(top);

      var facts = make('div', 'char-facts');
      var areaText = typeof unit.areaName === 'string' && unit.areaName ? unit.areaName + ' (' + String(unit.area) + ')' : 'ID ' + String(unit.area === undefined ? '—' : unit.area);
      var posText = num(unit.x) !== null && num(unit.y) !== null ? (Math.round(unit.x) + ', ' + Math.round(unit.y)) : '—';
      var factDefs = [
        { label: 'Level', value: num(unit.level) !== null ? formatNumber(unit.level) : '—' },
        { label: 'Area', value: areaText },
        { label: 'Position (x, y)', value: posText },
        { label: 'Experience', value: num(unit.experience) !== null ? formatNumber(unit.experience) : '—' }
      ];
      factDefs.forEach(function (f) {
        var box = make('div', 'fact-box');
        box.appendChild(make('span', 'label', f.label));
        box.appendChild(make('span', 'value', f.value));
        facts.appendChild(box);
      });
      frag.appendChild(facts);

      var vitals = make('div', 'vitals');
      var vitalsDefs = [
        { label: 'Life (HP)', cur: unit.life, max: unit.maxLife, cls: 'hp' },
        { label: 'Mana (MP)', cur: unit.mana, max: unit.maxMana, cls: 'mp' },
        { label: 'Stamina', cur: unit.stamina, max: unit.maxStamina, cls: 'stamina' }
      ];
      vitalsDefs.forEach(function (v) {
        var box = make('div', 'vital-box');
        var head = make('div', 'vital-head');
        head.appendChild(make('span', 'vital-name', v.label));
        var ratio = vitalRatio(v.cur, v.max);
        var curTxt = num(v.cur) !== null ? formatNumber(v.cur) : '—';
        var maxTxt = num(v.max) !== null && v.max > 0 ? formatNumber(v.max) : '—';
        head.appendChild(make('span', 'vital-nums', curTxt + ' / ' + maxTxt));
        box.appendChild(head);
        var pctText = ratio !== null ? Math.round(ratio * 100) + '%' : 'unavailable';
        box.appendChild(make('span', 'vital-pct', pctText));
        var bar = make('progress', 'vital-bar ' + v.cls);
        bar.max = ratio !== null && num(v.max) > 0 ? v.max : 1;
        bar.value = ratio !== null ? Math.max(0, Math.min(v.max, v.cur)) : 0;
        bar.setAttribute('aria-label', v.label);
        bar.setAttribute('aria-valuetext', (curTxt + ' of ' + maxTxt + ' (' + pctText + ')'));
        box.appendChild(bar);
        vitals.appendChild(box);
      });
      frag.appendChild(vitals);

      if (unit.isCorpse) {
        frag.appendChild(make('p', 'small neg', 'Character marked as corpse (isCorpse = true).'));
      }
      ui['char-body'].replaceChildren(frag);
    }

    function appendKv(container, label, text, valueClass) {
      var row = make('div', 'kv-row');
      row.appendChild(make('dt', '', label));
      row.appendChild(make('dd', valueClass || '', text));
      container.appendChild(row);
    }

    function renderStats(unit) {
      if (!unit) {
        var msg = 'Stat data unavailable';
        ui['core-attrs'].replaceChildren(makeEmptyKv(msg));
        ui['resists'].replaceChildren(makeEmptyKv(msg));
        ui['useful-stats'].replaceChildren(makeEmptyKv(msg));
        setText(ui['all-stats-summary'], 'All statValues (0)');
        ui['all-stats-body'].replaceChildren();
        return;
      }
      var coreFrag = doc.createDocumentFragment();
      CORE_ATTRS.forEach(function (a) {
        var v = statValue(unit, a.key);
        appendKv(coreFrag, a.label, v !== null ? formatNumber(v) : '—');
      });
      ui['core-attrs'].replaceChildren(coreFrag);

      var resFrag = doc.createDocumentFragment();
      RESISTS.forEach(function (r) {
        var v = statValue(unit, r.key);
        if (v === null && r.optional) return;
        appendKv(resFrag, r.label, v !== null ? formatNumber(v) + '%' : '—', v !== null && v < 0 ? 'neg' : '');
      });
      ui['resists'].replaceChildren(resFrag);

      var useful = selectUsefulStats(unit);
      var uFrag = doc.createDocumentFragment();
      if (!useful.length) uFrag.appendChild(makeEmptyKv('No useful statValues present'));
      useful.forEach(function (s) { appendKv(uFrag, s.label, s.text, s.raw < 0 ? 'neg' : ''); });
      ui['useful-stats'].replaceChildren(uFrag);

      var entries = isObj(unit.statValues) ? Object.keys(unit.statValues).sort() : [];
      setText(ui['all-stats-summary'], 'All statValues (' + entries.length + ')');
      var sFrag = doc.createDocumentFragment();
      entries.slice(0, LIMITS.allStats).forEach(function (k) {
        var tr = make('tr');
        tr.appendChild(make('td', 'mono small', k));
        tr.appendChild(make('td', 'num', formatNumber(unit.statValues[k])));
        sFrag.appendChild(tr);
      });
      ui['all-stats-body'].replaceChildren(sFrag);
    }

    function makeEmptyKv(text) {
      var row = make('div', 'kv-row');
      row.appendChild(make('dt', 'muted', text));
      row.appendChild(make('dd', 'muted', '—'));
      return row;
    }

    function renderEffects(unit) {
      var norm = normalizeStateList(unit);
      if (!unit) {
        setText(ui['effects-count'], '—');
        ui['effects-body'].replaceChildren(emptyMsg('Character unavailable — effects unknown.'));
        return;
      }
      if (!norm.available) {
        setText(ui['effects-count'], 'N/A');
        var nodes = [emptyMsg('stateList missing from API response (this API build only provides stateIds and masks).')];
        if (Array.isArray(unit.stateIds) && unit.stateIds.length > 0) {
          var det = make('details', 'all-stats');
          det.appendChild(make('summary', '', 'Technical stateIds (' + unit.stateIds.length + ')'));
          var list = make('p', 'mono small muted', unit.stateIds.slice(0, 191).map(function (v) { return String(v); }).join(', '));
          det.appendChild(list);
          nodes.push(det);
        }
        ui['effects-body'].replaceChildren.apply(ui['effects-body'], nodes);
        return;
      }
      setText(ui['effects-count'], String(unit.stateList.length));
      if (!norm.items.length) {
        ui['effects-body'].replaceChildren(emptyMsg('No active effects (stateList is empty).'));
        return;
      }
      var ul = make('ul', 'effect-list');
      norm.items.forEach(function (it) {
        var li = make('li', 'effect-chip', it.label);
        if (it.detail) li.appendChild(make('span', 'effect-detail', it.detail));
        ul.appendChild(li);
      });
      ui['effects-body'].replaceChildren(ul);
    }

    function renderWarnings(unit, source) {
      var items = [];
      function add(text, severe) { items.push({ text: text, severe: !!severe }); }
      if (state.snapshotUnavailable) add('Snapshot unavailable yet (503 snapshot_unavailable): first memory read has not completed successfully.', false);
      if (state.healthError) add('/health error: ' + state.healthError, true);
      if (state.snapshotError) add('/api/v1/snapshot error: ' + state.snapshotError, true);
      if (state.snapshot && (state.snapshot.stale || (state.health && state.health.stale))) {
        add('Data is stale (stale = true): this is the last saved snapshot, not current game state.', true);
      }
      if (state.health && state.health.attached === false) add('D2R process not attached (attached = false); worker retries attachment automatically.', false);
      if (state.health && state.health.lastError) add('Worker lastError: ' + String(state.health.lastError), true);
      if (state.transport.sseHadError && !state.sseFresh) add('Direct SSE stream /api/v1/events is temporarily unavailable — using fallback HTTP polling with reconnect.', false);
      if (state.snapshot && !state.snapshot.mainPlayer && !unit) add('Snapshot has no mainPlayer — character panel shows fallback data or an empty state.', false);

      var seenApi = {};
      if (state.snapshot && Array.isArray(state.snapshot.warnings)) {
        state.snapshot.warnings.forEach(function (w) {
          if (typeof w === 'string' && w.trim() !== '' && !seenApi[w]) {
            seenApi[w] = true;
            add(w, false);
          }
        });
      }
      var shown = items.slice(0, LIMITS.warnings);
      setText(ui['warn-count'], String(items.length));
      if (!shown.length) {
        ui['warn-body'].replaceChildren(emptyMsg('No warnings.'));
        return;
      }
      var ul = make('ul', 'warn-list');
      shown.forEach(function (it) {
        ul.appendChild(make('li', it.severe ? 'warn-severe' : '', it.text));
      });
      ui['warn-body'].replaceChildren(ul);
    }

    function renderSkills(unit) {
      var list = unit && Array.isArray(unit.skillList) ? unit.skillList : [];
      var filtered = selectSkills(list, {
        query: state.filters.skillQuery,
        sort: state.filters.skillSort,
        nonzeroOnly: state.filters.skillNonzero
      });
      setText(ui['skills-count'], String(list.length));
      if (!list.length) {
        ui['skills-body'].replaceChildren(emptyMsg(unit ? 'No skills found (skillList is empty).' : 'Skills unavailable until character data is received.'));
        setText(ui['skills-foot'], '');
        return;
      }
      if (!filtered.length) {
        ui['skills-body'].replaceChildren(emptyMsg('No matches for filter. Change the query or clear "Level > 0 only".'));
        setText(ui['skills-foot'], 'Showing 0 of ' + list.length + ' skills');
        return;
      }
      var rows = filtered.slice(0, LIMITS.skills);
      var table = make('table', 'data-table');
      var thead = make('thead');
      var hr = make('tr');
      hr.appendChild(make('th', '', 'Skill'));
      hr.appendChild(make('th', 'num', 'ID'));
      hr.appendChild(make('th', 'num', 'Lvl'));
      hr.appendChild(make('th', 'num', 'Charges'));
      thead.appendChild(hr);
      table.appendChild(thead);
      var tbody = make('tbody');
      rows.forEach(function (s) {
        var tr = make('tr');
        tr.appendChild(make('td', '', s.name));
        tr.appendChild(make('td', 'num', String(s.id)));
        tr.appendChild(make('td', 'num', formatNumber(s.level)));
        tr.appendChild(make('td', 'num', s.charges > 0 ? formatNumber(s.charges) : '—'));
        tbody.appendChild(tr);
      });
      table.appendChild(tbody);
      ui['skills-body'].replaceChildren(table);
      setText(ui['skills-foot'], 'Showing ' + rows.length + ' of ' + filtered.length + ' matching skills (' + list.length + ' total)');
    }

    function renderMonsters(unit) {
      var units = state.snapshot && Array.isArray(state.snapshot.units) ? state.snapshot.units : null;
      if (!units) {
        setText(ui['mon-count'], '0');
        ui['mon-body'].replaceChildren(emptyMsg(state.snapshotUnavailable ? 'Monsters unavailable: snapshot not published yet (503).' : 'Monster list unavailable until a snapshot is received.'));
        setText(ui['mon-foot'], '');
        return;
      }
      var res = selectMonsters(units, unit, {
        hideCorpses: state.filters.hideCorpses,
        maxDistance: state.filters.monRadius,
        sort: state.filters.monSort,
        query: state.filters.monQuery
      });
      var items = res.items;
      var rows = items.slice(0, LIMITS.monsters);
      setText(ui['mon-count'], String(items.length));
      if (!rows.length) {
        var msg = 'No monsters (unitType = 1) found or hidden by filter.';
        if (res.hiddenCorpses > 0 && state.filters.hideCorpses) msg += ' Corpses hidden: ' + res.hiddenCorpses + '.';
        ui['mon-body'].replaceChildren(emptyMsg(msg));
        setText(ui['mon-foot'], unit ? '' : 'Main player position unknown — distances not computed.');
        return;
      }
      var table = make('table', 'data-table');
      var thead = make('thead');
      var hr = make('tr');
      hr.appendChild(make('th', '', 'Monster'));
      hr.appendChild(make('th', 'num', 'txtId'));
      hr.appendChild(make('th', 'num', 'Lvl'));
      hr.appendChild(make('th', 'num', 'HP'));
      hr.appendChild(make('th', 'num', 'Dist.'));
      hr.appendChild(make('th', 'num', 'X, Y'));
      thead.appendChild(hr);
      table.appendChild(thead);
      var tbody = make('tbody');
      rows.forEach(function (entry) {
        var u = entry.unit;
        var tr = make('tr');
        var nameCell = make('td', '', entry.label);
        if (u.isCorpse) nameCell.appendChild(make('span', 'tag tag-corpse', 'corpse'));
        tr.appendChild(nameCell);
        tr.appendChild(make('td', 'num', u.txtFileNo !== undefined ? String(u.txtFileNo) : '—'));
        tr.appendChild(make('td', 'num', num(u.level) !== null && u.level > 0 ? String(u.level) : '—'));
        tr.appendChild(make('td', 'num', num(u.maxLife) !== null && u.maxLife > 0 ? (formatNumber(u.life) + '/' + formatNumber(u.maxLife)) : '—'));
        tr.appendChild(make('td', 'num', entry.distance !== null ? entry.distance.toFixed(1) : '—'));
        tr.appendChild(make('td', 'cell-mono', (num(u.x) !== null ? Math.round(u.x) : '—') + ', ' + (num(u.y) !== null ? Math.round(u.y) : '—')));
        tbody.appendChild(tr);
      });
      table.appendChild(tbody);
      ui['mon-body'].replaceChildren(table);
      var foot = 'Showing ' + rows.length + ' of ' + items.length + ' monsters';
      if (res.hiddenCorpses > 0) foot += ' · corpses hidden: ' + res.hiddenCorpses;
      if (!unit) foot += ' · no mainPlayer position: distance —';
      setText(ui['mon-foot'], foot);
    }

    function renderSessions() {
      var rows = state.sessions || [];
      setText(ui['sessions-count'], String(rows.length));
      setText(ui['sessions-foot'], state.sessionsError ? ('Sessions endpoint error: ' + state.sessionsError) : '');
      if (!rows.length) {
        ui['sessions-body'].replaceChildren(emptyMsg(
          state.sessionsError ? 'Sessions unavailable: ' + state.sessionsError : 'No sessions available yet (503 sessions_unavailable or waiting for first multi-session snapshot).'
        ));
        return;
      }
      var table = make('table', 'data-table compact');
      var thead = make('thead');
      var hr = make('tr');
      ['PID', 'Build', 'Primary', 'Character', 'Area', 'Life', 'Warnings'].forEach(function (label, idx) {
        hr.appendChild(make('th', idx === 6 ? 'num' : '', label));
      });
      thead.appendChild(hr);
      table.appendChild(thead);
      var tbody = make('tbody');
      rows.forEach(function (r) {
        var tr = make('tr');
        tr.appendChild(make('td', 'mono', r.pidText));
        tr.appendChild(make('td', 'mono', r.build));
        var primaryCell = make('td');
        if (r.primary) primaryCell.appendChild(make('span', 'badge badge-ok', 'Primary'));
        else primaryCell.appendChild(make('span', 'muted', '—'));
        tr.appendChild(primaryCell);
        tr.appendChild(make('td', '', r.character));
        tr.appendChild(make('td', '', r.area));
        tr.appendChild(make('td', 'mono', r.lifeText));
        tr.appendChild(make('td', 'num', String(r.warningCount)));
        tbody.appendChild(tr);
      });
      table.appendChild(tbody);
      ui['sessions-body'].replaceChildren(table);
    }

    function render() {
      renderStatus();
      renderSessions();
      var resolved = resolveCharacter(state.snapshot, state.extras);
      var unit = resolved.unit;
      renderCharacter(unit, resolved.source);
      renderStats(unit);
      renderEffects(unit);
      renderWarnings(unit, resolved.source);
      renderSkills(unit);
      renderMonsters(unit);
    }

    ui['btn-refresh'].addEventListener('click', function () {
      runCycle(true);
    });

    ui['skill-query'].addEventListener('input', function (ev) {
      state.filters.skillQuery = ev.target.value || '';
      renderSkills(resolveCharacter(state.snapshot, state.extras).unit);
    });
    ui['skill-sort'].addEventListener('change', function (ev) {
      state.filters.skillSort = ev.target.value || 'level';
      renderSkills(resolveCharacter(state.snapshot, state.extras).unit);
    });
    ui['skill-nonzero'].addEventListener('change', function (ev) {
      state.filters.skillNonzero = ev.target.checked === true;
      renderSkills(resolveCharacter(state.snapshot, state.extras).unit);
    });

    ui['mon-hide-corpses'].addEventListener('change', function (ev) {
      state.filters.hideCorpses = ev.target.checked === true;
      renderMonsters(resolveCharacter(state.snapshot, state.extras).unit);
    });
    ui['mon-radius'].addEventListener('change', function (ev) {
      state.filters.monRadius = ev.target.value || 'all';
      renderMonsters(resolveCharacter(state.snapshot, state.extras).unit);
    });
    ui['mon-sort'].addEventListener('change', function (ev) {
      state.filters.monSort = ev.target.value || 'distance';
      renderMonsters(resolveCharacter(state.snapshot, state.extras).unit);
    });
    ui['mon-query'].addEventListener('input', function (ev) {
      state.filters.monQuery = ev.target.value || '';
      renderMonsters(resolveCharacter(state.snapshot, state.extras).unit);
    });

    doc.addEventListener('visibilitychange', function () {
      if (doc.visibilityState === 'visible') runCycle(false);
    });

    render();
    connectSSE();
    runCycle(false);
  }

  return {
    API: API,
    LIMITS: LIMITS,
    TIMING: TIMING,
    CLASS_NAMES: CLASS_NAMES,
    isObj: isObj,
    formatNumber: formatNumber,
    formatTime: formatTime,
    formatAge: formatAge,
    vitalRatio: vitalRatio,
    computeDistance: computeDistance,
    monsterLabel: monsterLabel,
    selectMonsters: selectMonsters,
    normalizeSkills: normalizeSkills,
    selectSkills: selectSkills,
    unwrapUnit: unwrapUnit,
    resolveCharacter: resolveCharacter,
    createExtrasState: createExtrasState,
    syncExtrasSnapshot: syncExtrasSnapshot,
    applyExtraSuccess: applyExtraSuccess,
    applyExtraError: applyExtraError,
    normalizeStateList: normalizeStateList,
    selectUsefulStats: selectUsefulStats,
    parseSnapshotEvent: parseSnapshotEvent,
    sessionSummaries: sessionSummaries,
    computeStatusModel: computeStatusModel,
    createSingleFlight: createSingleFlight,
    startApp: startApp
  };
});
