// Liv Analytics: Pull from OPL (opleague.pro). Paste this whole file into a Supabase Edge Function named opl-pull.
// Supabase provides SUPABASE_URL, SUPABASE_ANON_KEY and SUPABASE_SERVICE_ROLE_KEY by itself. No keys belong in this file.
// An OPL bracket page carries every match (its date, maps and map scores) in the page itself, so one page read covers
// an event. A round-robin page lists its matches with dates and scores; the map played (and who picked it, and the
// starting sides) is on each match page, so those are read one by one. A team page lists the events the team played in.
import { createClient } from 'npm:@supabase/supabase-js@2';

const ORIGINS = ['https://livanalytics.xyz', 'https://www.livanalytics.xyz', 'https://livvyrpl.github.io'];
const UA = 'Mozilla/5.0 (compatible; LivAnalytics/1.0)';
const TZ = 'America/New_York'; // dates as OPL shows them in this time zone (Liquipedia uses event-local dates too)
const GAP_MS = 1500; // between page reads, to go easy on OPL

const wait = ms => new Promise(r => setTimeout(r, ms));
let last = 0;
async function page(url) {
  const d = last + GAP_MS - Date.now(); if (d > 0) await wait(d); last = Date.now();
  const r = await fetch(url, { headers: { 'User-Agent': UA, Cookie: 'TimeZone=' + TZ, 'Accept-Language': 'en' } });
  if (!r.ok) throw new Error(`OPL answered ${r.status} for ${url}`);
  return await r.text();
}
const squash = s => String(s || '').toLowerCase().replace(/[^a-z0-9]/g, '');
const MAPS = ['Bank', 'Border', 'Chalet', 'Clubhouse', 'Coastline', 'Consulate', 'Emerald Plains', 'Fortress', 'Kafe Dostoyevsky', 'Kanal', 'Lair', 'Nighthaven Labs', 'Oregon', 'Outback', 'Skyscraper', 'Stadium Bravo', 'Theme Park', 'Villa', 'Yacht'];
const mapName = m => { const k = squash(m); return MAPS.find(x => squash(x) === k || squash(x).startsWith(k)) || String(m || '').replace(/\b\w/g, c => c.toUpperCase()); };
const MONTHS = { jan: 1, feb: 2, mar: 3, apr: 4, may: 5, jun: 6, jul: 7, aug: 8, sep: 9, oct: 10, nov: 11, dec: 12 };
// "Nov. 21. 2026 - 12:48am EST" -> 2026-11-21
const dateOf = s => { const m = /([A-Za-z]{3})[a-z]*\.?\s*(\d{1,2})\.?\s*(\d{4})/.exec(String(s || '')); if (!m || !MONTHS[m[1].toLowerCase()]) return ''; return `${m[3]}-${String(MONTHS[m[1].toLowerCase()]).padStart(2, '0')}-${m[2].padStart(2, '0')}`; };
const eventUrl = u => { const m = /^https?:\/\/(?:www\.)?opleague\.pro\/event\/(\d+[^/?#]*)/i.exec(String(u).trim()); return m ? `https://www.opleague.pro/event/${m[1]}/course` : null; };
const teamUrl = u => { const m = /^https?:\/\/(?:www\.)?opleague\.pro\/team\/(\d+[^/?#]*)/i.exec(String(u).trim()); return m ? `https://www.opleague.pro/team/${m[1]}` : null; };
const fake = t => !t?.name || Number(t.id) < 0 || /^(tbd|default win|bye|freilos)$/i.test(t.name.trim());

const unesc = s => String(s || '').replace(/&amp;/g, '&').replace(/&#0?39;|&apos;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>').trim();
const titleOf = html => {
  const title = unesc(/<title>\s*(?:Course\s*-\s*)?([^<|]+?)\s*(?:&#124;|\|)/i.exec(html)?.[1] || '');
  const parts = title.split(' - ').map(x => x.trim()).filter(Boolean);
  return { title, league: parts[0] || 'OPL', phase: parts.slice(1).join(' - ') || 'Playoffs' };
};
// a round-robin (or league) page: its played matches, with dates and the round score (forfeits and unplayed ones left out)
function parseRR(html) {
  const i = html.indexOf('var response = ');
  if (i < 0) return null;
  let raw = html.slice(i + 15); raw = raw.slice(0, raw.indexOf('\n')).trim().replace(/;$/, '');
  let d; try { d = JSON.parse(raw); } catch { return null; }
  const M = d?.summary?.matches; if (!M || typeof M !== 'object') return null;
  const matches = [];
  for (const list of Object.values(M)) for (const m of (Array.isArray(list) ? list : [])) {
    const a = m.team_info?.team1_info, b = m.team_info?.team2_info, t1 = { id: a?.team_ID, name: unesc(a?.team_name) }, t2 = { id: b?.team_ID, name: unesc(b?.team_name) };
    if (fake(t1) || fake(t2)) continue;
    const s1 = /^\d+$/.test(String(m.team1_score)) ? +m.team1_score : null, s2 = /^\d+$/.test(String(m.team2_score)) ? +m.team2_score : null;
    if (s1 === null || s2 === null || s1 + s2 === 0) continue;
    const date = dateOf(m.matchup_played_on); if (!date || !/^https:\/\/www\.opleague\.pro\/match\//.test(m.matchup_url || '')) continue;
    matches.push({ url: m.matchup_url, date, team: t1.name, opponent: t2.name, s1, s2 });
  }
  return { ...titleOf(html), matches };
}
// a match page: the maps picked, who picked each and which side a team started on
function parseMatch(html) {
  const bo = +(/var best_of = (\d+)/.exec(html)?.[1] || 1), picks = [];
  for (const p of html.split('class="mapban-v2__map ').slice(1)) {
    if (!p.startsWith('--pick')) continue;
    const blk = p.slice(0, 4000), map = /mapban-v2__map-name">\s*([^<]+?)\s*</.exec(blk)?.[1];
    if (!map) continue;
    const sd = /title="([^"]+?) starts on (def|att|atk)/i.exec(blk);
    picks.push({ map: mapName(unesc(map)), by: unesc(/class="mapban-v2__team-image"\s*title="([^"]*)"/.exec(blk)?.[1]), starter: sd ? unesc(sd[1]) : '', side: sd ? (/^def/i.test(sd[2]) ? 'defense' : 'attack') : '' });
  }
  return { bo, picks };
}
const isRR = html => html.indexOf('var full_data = ') < 0 && !!parseRR(html);
function parseEvent(html, url) {
  const i = html.indexOf('var full_data = ');
  if (i < 0) throw new Error('This OPL page has no bracket or round robin the site can read.');
  const raw = html.slice(i + 16, html.indexOf('</script>', i)).trim().replace(/;\s*$/, '');
  const data = JSON.parse(raw);
  const { title, league, phase } = titleOf(html);
  const games = [];
  for (const r of Object.values(data.rounds || {})) for (const m of r.matches || []) {
    const [a, b] = m.teams || [];
    if (fake(a) || fake(b)) continue;
    const date = dateOf(m.popover?.match_date);
    if (!date) continue;
    for (const g of m.popover?.rounds || []) {
      const s1 = /^\d+$/.test(String(g.team_1_score)) ? +g.team_1_score : null, s2 = /^\d+$/.test(String(g.team_2_score)) ? +g.team_2_score : null;
      if (!g.map_name || /^tbd$/i.test(g.map_name) || s1 === null || s2 === null || s1 + s2 === 0) continue;
      games.push({ match_date: date, team: a.name.trim(), opponent: b.name.trim(), map: mapName(g.map_name), league, phase, round_score: `${s1}-${s2}`, total_rounds: s1 + s2, result: s1 > s2 ? 'W' : s1 < s2 ? 'L' : 'D', source_name: 'OPL', source_link: m.match_link || url });
    }
  }
  return { title, league, games };
}

function handlerFor(admin) {
  return {
    // a link: one event, or a team's events
    async resolve(b) {
      const ev = eventUrl(b.url);
      if (ev) { const h = await page(ev), rr = isRR(h) ? parseRR(h) : null, p = rr || parseEvent(h, ev); return { kind: 'event', events: [{ url: ev, title: p.title, matches: rr ? rr.matches.length : undefined }] }; }
      const tm = teamUrl(b.url);
      if (!tm) throw new Error('Paste an OPL event or team link (opleague.pro/event/... or opleague.pro/team/...).');
      const htmls = [await page(tm), await page(tm + '/completed-events')], seen = new Map();
      for (const h of htmls) for (const x of h.matchAll(/href="(https:\/\/www\.opleague\.pro\/event\/(\d+)-([^"/]+)\/course)"/g)) if (!seen.has(x[2])) seen.set(x[2], { url: x[1], title: x[3].replace(/([a-z])([A-Z0-9])/g, '$1 $2') });
      const name = (/team name\s*<\/[^>]+>\s*<[^>]+>\s*([^<]+)/i.exec(htmls[0])?.[1] || '').trim();
      return { kind: 'team', name, events: [...seen.values()] };
    },
    // one event: saves the games of the chosen teams (games already saved get the OPL link filled in instead)
    async pull(b) {
      const ev = eventUrl(b.url); if (!ev) throw new Error('Not an OPL event link.');
      const h0 = await page(ev), rr = isRR(h0) ? parseRR(h0) : null, p = rr ? { title: rr.title, games: [] } : parseEvent(h0, ev), want = new Set([...(b.teams || []), ...Object.keys(b.names || {}).filter(k => (b.teams || []).some(t => squash(b.names[k]) === squash(t)))].map(squash).filter(Boolean));
      // names the site already knows (its teams and their aliases) are used for OPL's spellings (DareEsports = Dare Esports)
      const known = new Map(Object.entries(b.names || {}).map(([k, v]) => [squash(k), String(v)]));
      const alias = new Map((b.teams || []).map(x => [squash(x), String(b.canon || x)])), fix = x => alias.get(squash(x)) || known.get(squash(x)) || x;
      let noMap = 0;
      if (rr) {
        // only the chosen teams' matches (and from the start date) are opened, one page each
        for (const m of rr.matches.filter(m => (!want.size || want.has(squash(m.team)) || want.has(squash(m.opponent))) && (!b.from || m.date >= b.from))) {
          let mp; try { mp = parseMatch(await page(m.url)); } catch { noMap++; continue; }
          // one map: the match score is that map's score (a longer series has no per-map score on these pages)
          if (mp.picks.length !== 1) { noMap++; continue; }
          const k = mp.picks[0], side = !k.side ? '' : squash(k.starter) === squash(m.team) ? k.side : squash(k.starter) === squash(m.opponent) ? (k.side === 'attack' ? 'defense' : 'attack') : '';
          p.games.push({ match_date: m.date, team: m.team, opponent: m.opponent, map: k.map, league: rr.league, phase: rr.phase, round_score: `${m.s1}-${m.s2}`, total_rounds: m.s1 + m.s2, result: m.s1 > m.s2 ? 'W' : m.s1 < m.s2 ? 'L' : 'D', start_side: side, picked_by: k.by, source_name: 'OPL', source_link: m.url });
        }
      }
      const keep = p.games.filter(g => (!want.size || want.has(squash(g.team)) || want.has(squash(g.opponent))) && (!b.from || g.match_date >= b.from)).map(g => ({ ...g, team: fix(g.team), opponent: fix(g.opponent) }));
      if (!keep.length) return { title: p.title, matches: 0, skipped: 0, filled: 0, page_games: p.games.length, no_map: noMap };
      // the same game already saved from another source (same teams and map, at most a day apart): only fill its gaps
      const day = d => Date.parse(d + 'T00:00:00Z'), shift = (d, n) => new Date(day(d) + n * 864e5).toISOString().slice(0, 10), key = (a, c, m) => [squash(a), squash(c)].sort().join('|') + '|' + squash(m);
      const days = [...new Set(keep.flatMap(g => [shift(g.match_date, -1), g.match_date, shift(g.match_date, 1)]))];
      const ex = await admin.from('scout_matches').select('id,match_date,team,opponent,map,source_name,source_link,league,start_side,picked_by').eq('owner_team_id', b.team_id).in('match_date', days);
      if (ex.error) throw new Error(ex.error.message);
      const fresh = [];let filled = 0;
      for (const g of keep) {
        const hit = (ex.data || []).find(x => key(x.team, x.opponent, x.map) === key(g.team, g.opponent, g.map) && Math.abs(day(x.match_date) - day(g.match_date)) <= 864e5);
        if (!hit) { fresh.push({ ...g, owner_team_id: b.team_id }); continue; }
        const up = {};
        if (!String(hit.source_link || '').trim()) up.source_link = g.source_link;
        if (!String(hit.source_name || '').trim()) up.source_name = 'OPL';
        if (!String(hit.league || '').trim()) up.league = g.league;
        if (g.start_side && !String(hit.start_side || '').trim()) up.start_side = g.start_side;
        if (g.picked_by && !String(hit.picked_by || '').trim()) up.picked_by = g.picked_by;
        if (Object.keys(up).length && !(await admin.from('scout_matches').update(up).eq('id', hit.id)).error) filled++;
      }
      let added = 0;
      if (fresh.length) { const r = await admin.from('scout_matches').upsert(fresh, { onConflict: 'owner_team_id,match_date,dedupe_key', ignoreDuplicates: true }).select('id'); if (r.error) throw new Error(r.error.message); added = (r.data || []).length; }
      return { title: p.title, matches: added, skipped: keep.length - added - filled, filled, page_games: p.games.length, no_map: noMap };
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
