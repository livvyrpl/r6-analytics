// Liv Analytics: Pull from Challengermode. Paste this whole file into a Supabase Edge Function named cm-pull.
// Supabase provides SUPABASE_URL, SUPABASE_ANON_KEY and SUPABASE_SERVICE_ROLE_KEY by itself. No keys belong in this file.
// A Challengermode tournament page loads its bracket from small public records (objects): the tournament lists its
// brackets, a bracket lists its matches, a match lists its games, and each game has the map, the starting sides, the
// round score and the map veto (bans and picks). Only the chosen teams' games are opened, a few at a time.
import { createClient } from 'npm:@supabase/supabase-js@2';

const ORIGINS = ['https://livanalytics.xyz', 'https://www.livanalytics.xyz', 'https://livvyrpl.github.io'];
const UA = 'Mozilla/5.0 (compatible; LivAnalytics/1.0)';
const API = 'https://ap2.challengermode.com/arena/objects/';
const TZ = 'America/New_York'; // game dates as the day it was in this time zone (same as the OPL pull)
const AT_ONCE = 10; // records read at the same time, to go easy on Challengermode

const wait = ms => new Promise(r => setTimeout(r, ms));
// (asked for as text/plain with the site as referrer, like Challengermode's own pages: asking for JSON fails on some records)
// one record by its name, like cm:tournament:<id>; a missing record gives null
async function obj(urn) {
  for (let i = 0; i < 4; i++) {
    const r = await fetch(API + encodeURIComponent(btoa(urn)), { headers: { 'User-Agent': UA, Accept: 'text/plain', Referer: 'https://www.challengermode.com/' } });
    if (r.status === 404) return null;
    if (r.status === 429 || r.status >= 500) { await wait(1500 * (i + 1)); continue; }
    if (!r.ok) throw new Error(`Challengermode answered ${r.status}`);
    return JSON.parse(await r.text());
  }
  throw new Error('Challengermode is busy. Try again in a minute; anything already saved stays.');
}
// reads a list of records a few at a time (a record that fails gives null)
async function many(urns) {
  const out = new Array(urns.length); let i = 0;
  await Promise.all(Array.from({ length: Math.min(AT_ONCE, urns.length) }, async () => {
    while (i < urns.length) { const k = i++; try { out[k] = await obj(urns[k]); } catch { out[k] = null; } }
  }));
  return out;
}
// runs f on every item, n at a time
async function each(items, n, f) { let i = 0; await Promise.all(Array.from({ length: Math.min(n, items.length) }, async () => { while (i < items.length) await f(items[i++]); })); }
const squash = s => String(s || '').toLowerCase().replace(/[^a-z0-9]/g, '');
const MAPS = ['Bank', 'Border', 'Chalet', 'Clubhouse', 'Coastline', 'Consulate', 'Emerald Plains', 'Fortress', 'Kafe Dostoyevsky', 'Kanal', 'Lair', 'Nighthaven Labs', 'Oregon', 'Outback', 'Skyscraper', 'Stadium Bravo', 'Theme Park', 'Villa', 'Yacht'];
const mapName = m => { const k = squash(m); if (!k) return ''; return MAPS.find(x => squash(x) === k || squash(x).startsWith(k)) || String(m || '').trim(); };
// Challengermode times are UTC without a zone mark
const dayOf = s => { if (!s) return ''; const d = new Date(/Z|[+-]\d\d:?\d\d$/.test(s) ? s : s + 'Z'); return isNaN(+d) ? '' : new Intl.DateTimeFormat('en-CA', { timeZone: TZ, year: 'numeric', month: '2-digit', day: '2-digit' }).format(d); };
const tidOf = u => /challengermode\.com\/(?:[^?#]*\/)?tournaments\/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/i.exec(String(u).trim())?.[1] || null;
const roundName = (n, i, elim) => !elim ? `Round ${i + 1}` : n === 1 ? 'Final' : n === 2 ? 'Semifinals' : n === 4 ? 'Quarterfinals' : `Round of ${n * 2}`;

// every bracket of a tournament with its matches by round
async function bracketsOf(t) {
  const ids = new Set(t.Bracket2Ids || []);
  for (const st of [...(t.TopLevelBracketStages || []), ...(t.PlayingBracketStages || [])]) for (const b of st.BracketIds || []) ids.add(b);
  const out = [];
  for (const b of await many([...ids].map(id => 'cm:tournament_bracket2:' + id))) {
    if (!b) continue;
    const rounds = Array.isArray(b.Match2Ids) && b.Match2Ids.length ? b.Match2Ids : (b.Rounds || []).map(r => r.MatchIds || []), stages = (t.TopLevelBracketStages || []).length;
    rounds.forEach((ms, i) => { for (const m of ms || []) out.push({ id: m, phase: (stages > 1 ? `Stage ${(b.StageIndex || 0) + 1} ` : '') + roundName(ms.length, i, b.IsElimination !== false) }); });
  }
  return out;
}

function handlerFor(admin) {
  return {
    async resolve(b) {
      const id = tidOf(b.url);
      if (!id) throw new Error('Paste a Challengermode tournament link (challengermode.com/.../tournaments/...).');
      const t = await obj('cm:tournament:' + id);
      if (!t) throw new Error('That Challengermode tournament was not found. Check the link.');
      return { kind: 'event', events: [{ url: `https://www.challengermode.com/tournaments/${id}`, title: t.Name || 'Challengermode tournament' }] };
    },
    // one tournament: saves the chosen teams' games and map vetoes (games already saved get the link filled in instead)
    async pull(b) {
      const id = tidOf(b.url); if (!id) throw new Error('Not a Challengermode tournament link.');
      const t = await obj('cm:tournament:' + id); if (!t) throw new Error('That Challengermode tournament was not found.');
      const title = t.Name || 'Challengermode', league = title;
      const slots = await bracketsOf(t), M = await many(slots.map(s => 'cm:tournament_match2:' + s.id));
      // played matches with two real teams
      const played = [];
      M.forEach((m, i) => { const tm = (m?.Teams || []).filter(x => x && x.Id && !x.IsBye); if (m && tm.length === 2 && (m.Challenge2Ids || []).length) played.push({ m, phase: slots[i].phase, a: tm.find(x => x.LineupNumber === 0) || tm[0], b: tm.find(x => x.LineupNumber === 1) || tm[1] }); });
      const tids = [...new Set(played.flatMap(p => [p.a.Id, p.b.Id]))], TT = await many(tids.map(x => 'cm:tournament_team:' + x)), nameOf = new Map(tids.map((x, i) => [x, String(TT[i]?.Name || '').trim()]));
      const want = new Set([...(b.teams || []), ...Object.keys(b.names || {}).filter(k => (b.teams || []).some(x => squash(b.names[k]) === squash(x)))].map(squash).filter(Boolean));
      const known = new Map(Object.entries(b.names || {}).map(([k, v]) => [squash(k), String(v)]));
      const alias = new Map((b.teams || []).map(x => [squash(x), String(b.canon || x)])), fix = x => alias.get(squash(x)) || known.get(squash(x)) || x;
      const mine = played.filter(p => { const A = nameOf.get(p.a.Id), B = nameOf.get(p.b.Id); return A && B && (!want.size || want.has(squash(A)) || want.has(squash(B))); });
      const games = [], vetoes = []; let noMap = 0;
      // several matches at the same time (each reads its games a few at a time)
      await each(mine, 4, async p => {
        const A = nameOf.get(p.a.Id), B = nameOf.get(p.b.Id), bo = p.m.BestOf || 1;
        const C2 = (await many(p.m.Challenge2Ids.map(x => 'cm:tournament_challenge2:' + x))).filter(c => c?.ChallengeId);
        const CH = await many(C2.map(c => 'cm:challenge:' + c.ChallengeId)), RG = await many(C2.map(c => 'cm:rainbowsix_game:' + c.ChallengeId));
        let vetoDone = false, mSteps = [];
        for (let i = 0; i < C2.length; i++) {
          const ch = CH[i], g = RG[i]; if (!ch) continue;
          const date = dayOf(ch.StartTime || C2[i].DateCompleted || ch.DateCreated); if (b.from && date < b.from) continue;
          // team numbers in this game: 0 and 1, tied to the bracket teams by their ids
          const num = new Map((ch.Teams || []).map(x => [x.ExternalId, x])), ta = num.get(p.a.Id), tb = num.get(p.b.Id);
          if (!ta || !tb || !date) continue;
          const nameByNum = n => n === ta.TeamNumber ? A : n === tb.TeamNumber ? B : '';
          // the map veto of the match (once per match): bans, picks and the decider
          let picker = '';
          if (g?.MatchId && !vetoDone) {
            vetoDone = true;
            const rm = await obj('cm:rainbowsix_match:' + g.MatchId).catch(() => null), mv = (rm?.Vetos || []).find(v => /_map$/.test(v.ExternalId || '')) || (rm?.Vetos || []).find(v => (v.VetoPool || []).some(o => /^\d+$/.test(o.ExternalId)));
            if (mv?.Result?.Results?.length) {
              const title = new Map((mv.VetoPool || []).map(o => [String(o.ExternalId), o.Title])), steps = [];
              for (const r of mv.Result.Results) {
                if (!/^\d+$/.test(String(r.ExternalId))) continue; // side picks (Attacker / Defender)
                const map = mapName(title.get(String(r.ExternalId)) || ''); if (!map) continue;
                const who = r.TeamNumber == null ? '' : nameByNum(r.TeamNumber);
                steps.push({ type: /ban/i.test(r.ActionName) ? 'ban' : who ? 'pick' : 'decider', team: who ? fix(who) : null, map });
              }
              const of = (w, n) => steps.filter(s => s.type === w && s.team === fix(n)).map(s => s.map);
              const b1 = of('ban', A), b2 = of('ban', B), p1 = of('pick', A), p2 = of('pick', B);
              if (steps.length) vetoes.push({ veto_date: date, team: fix(A), opponent: fix(B), league, phase: p.phase, t1_ban_1: b1[0] || '', t1_ban_2: b1[1] || '', t1_ban_3: b1[2] || '', t1_ban_4: b1[3] || '', t2_ban_1: b2[0] || '', t2_ban_2: b2[1] || '', t2_ban_3: b2[2] || '', t2_ban_4: b2[3] || '', t1_pick: p1[0] || '', t2_pick: p2[0] || '', t1_pick_2: p1[1] || '', t2_pick_2: p2[1] || '', decider: steps.find(s => s.type === 'decider')?.map || '', format: `Bo${bo}`, source: 'Challengermode', steps });
              mSteps = steps;
            }
          }
          const map = mapName(g?.Map?.Title || '');
          if (!map) { noMap++; continue; }
          const s1 = +ta.Score, s2 = +tb.Score;
          if (!Number.isFinite(s1) || !Number.isFinite(s2) || s1 + s2 === 0) continue;
          picker = mSteps.find(s => s.map === map && s.type === 'pick')?.team || '';
          const pos = g?.StartingPositionsByTeamNumber || {}, sa = pos[String(ta.TeamNumber)], side = /^att/i.test(sa || '') ? 'attack' : /^def/i.test(sa || '') ? 'defense' : '';
          games.push({ match_date: date, team: fix(A), opponent: fix(B), map, league, phase: p.phase, round_score: `${s1}-${s2}`, total_rounds: s1 + s2, result: s1 > s2 ? 'W' : s1 < s2 ? 'L' : 'D', start_side: side, picked_by: picker, source_name: 'Challengermode', source_link: `https://www.challengermode.com/games/${ch.Id || C2[i].ChallengeId}` });
        }
      });
      if (!games.length && !vetoes.length) return { title, matches: 0, vetoes: 0, skipped: 0, filled: 0, page_games: played.length, no_map: noMap };
      // the same game already saved from another source (same teams and map, at most a day apart): only fill its gaps
      const day = d => Date.parse(d + 'T00:00:00Z'), shift = (d, n) => new Date(day(d) + n * 864e5).toISOString().slice(0, 10), key = (a, c, m) => [squash(a), squash(c)].sort().join('|') + '|' + squash(m);
      const days = [...new Set(games.flatMap(g => [shift(g.match_date, -1), g.match_date, shift(g.match_date, 1)]))];
      const fresh = []; let filled = 0;
      if (days.length) {
        const ex = await admin.from('scout_matches').select('id,match_date,team,opponent,map,source_name,source_link,league,start_side,picked_by').eq('owner_team_id', b.team_id).in('match_date', days);
        if (ex.error) throw new Error(ex.error.message);
        for (const g of games) {
          const hit = (ex.data || []).find(x => key(x.team, x.opponent, x.map) === key(g.team, g.opponent, g.map) && Math.abs(day(x.match_date) - day(g.match_date)) <= 864e5);
          if (!hit) { fresh.push({ ...g, owner_team_id: b.team_id }); continue; }
          const up = {}, flip = squash(hit.team) !== squash(g.team);
          if (!String(hit.source_link || '').trim()) up.source_link = g.source_link;
          if (!String(hit.source_name || '').trim()) up.source_name = 'Challengermode';
          if (!String(hit.league || '').trim()) up.league = g.league;
          if (g.start_side && !String(hit.start_side || '').trim()) up.start_side = flip ? (g.start_side === 'attack' ? 'defense' : 'attack') : g.start_side;
          if (g.picked_by && !String(hit.picked_by || '').trim()) up.picked_by = g.picked_by;
          if (Object.keys(up).length && !(await admin.from('scout_matches').update(up).eq('id', hit.id)).error) filled++;
        }
      }
      let added = 0, vAdded = 0;
      if (fresh.length) { const r = await admin.from('scout_matches').upsert(fresh, { onConflict: 'owner_team_id,match_date,dedupe_key', ignoreDuplicates: true }).select('id'); if (r.error) throw new Error(r.error.message); added = (r.data || []).length; }
      if (vetoes.length) {
        // a veto already saved for these teams on that day (either order) is left alone
        const vd = [...new Set(vetoes.map(v => v.veto_date))], ev = await admin.from('scout_vetoes').select('veto_date,team,opponent').eq('owner_team_id', b.team_id).in('veto_date', vd);
        const have = new Set((ev.data || []).map(v => v.veto_date + '|' + [squash(v.team), squash(v.opponent)].sort().join('|')));
        const nv = vetoes.filter(v => !have.has(v.veto_date + '|' + [squash(v.team), squash(v.opponent)].sort().join('|'))).map(v => ({ ...v, owner_team_id: b.team_id }));
        if (nv.length) {
          let r = await admin.from('scout_vetoes').upsert(nv, { onConflict: 'owner_team_id,veto_date,dedupe_key', ignoreDuplicates: true }).select('id');
          // older databases without the second-pick or steps columns
          if (r.error && /t1_pick_2|t2_pick_2|steps/i.test(r.error.message)) r = await admin.from('scout_vetoes').upsert(nv.map(({ t1_pick_2, t2_pick_2, steps, ...v }) => v), { onConflict: 'owner_team_id,veto_date,dedupe_key', ignoreDuplicates: true }).select('id');
          if (!r.error) vAdded = (r.data || []).length;
        }
      }
      return { title, matches: added, vetoes: vAdded, skipped: games.length - added - filled, filled, page_games: played.length, no_map: noMap };
    },
  };
}

const cors = req => { const o = req.headers.get('origin') || ''; return { 'Access-Control-Allow-Origin': ORIGINS.includes(o) ? o : ORIGINS[0], 'Access-Control-Allow-Headers': 'authorization, x-client-info, apikey, content-type', 'Access-Control-Allow-Methods': 'POST, OPTIONS', Vary: 'Origin' }; };
Deno.serve(async req => {
  const headers = { ...cors(req), 'Content-Type': 'application/json' }, send = (o, status = 200) => new Response(JSON.stringify(o), { status, headers });
  if (req.method === 'OPTIONS') return new Response('ok', { headers });
  try {
    const body = await req.json(), auth = req.headers.get('Authorization') || '', url = Deno.env.get('SUPABASE_URL');
    if (!/^[0-9a-f-]{36}$/i.test(body.team_id || '')) return send({ error: 'No team selected.' }, 400);
    // the signed-in person must be a coach, assistant coach or analyst of this team, or the owner or an admin
    const user = createClient(url, Deno.env.get('SUPABASE_ANON_KEY'), { global: { headers: { Authorization: auth } } });
    const who = await user.auth.getUser(auth.replace(/^Bearer\s+/i, ''));
    if (who.error || !who.data?.user) return send({ error: 'Please sign in again.' }, 401);
    const can = await user.rpc('can_edit_scrims', { t: body.team_id });
    if (can.error || can.data !== true) return send({ error: 'You do not have permission to pull data for this team.' }, 403);
    const acts = handlerFor(createClient(url, Deno.env.get('SUPABASE_SERVICE_ROLE_KEY')));
    if (!Object.hasOwn(acts, body.action)) return send({ error: 'Unknown action.' }, 400);
    return send(await acts[body.action](body));
  } catch (e) {
    return send({ error: String(e?.message || e) }, 500);
  }
});
