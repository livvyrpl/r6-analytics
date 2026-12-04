// Supabase Edge Function: liquipedia-logos
// Finds each team's logo on its Liquipedia page and sends the picture back (full size PNG), so the site can save it
// in its own logo storage and work out the team colour. Only signed-in users of the site can call it (Verify JWT on).
// Liquipedia asks for at most one API request every 2 seconds, so a big batch takes a little while.
const ORIGINS = ['https://livanalytics.xyz', 'https://www.livanalytics.xyz', 'https://livvyrpl.github.io'];
const cors = (o: string | null) => ({
  'Access-Control-Allow-Origin': o && (ORIGINS.includes(o) || /^http:\/\/localhost(:\d+)?$/.test(o)) ? o : ORIGINS[0],
  'Access-Control-Allow-Headers': 'authorization, x-client-info, apikey, content-type',
  'Access-Control-Allow-Methods': 'POST, OPTIONS',
  'Vary': 'Origin',
});
const API = 'https://liquipedia.net/rainbowsix/api.php';
const HEAD = { 'User-Agent': 'LivAnalytics/1.0 (https://livanalytics.xyz)', 'Accept-Encoding': 'gzip' };
const nap = (ms: number) => new Promise((r) => setTimeout(r, ms));
let last = 0;
async function api(params: Record<string, string>) {
  const wait = last + 2100 - Date.now();
  if (wait > 0) await nap(wait);
  last = Date.now();
  const r = await fetch(API + '?' + new URLSearchParams({ format: 'json', formatversion: '2', ...params }), { headers: HEAD });
  if (!r.ok) throw new Error('Liquipedia answered ' + r.status);
  return await r.json();
}
const sq = (s: string) => s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]/g, '');

// the team's own logo among the pictures on its page: named after the team, the square logo before the one with the name written out,
// dark-mode version first, newest year first
function pick(page: string, files: string[]) {
  const p = sq(page.replace(/\(.*?\)/g, '')), words = page.toLowerCase().replace(/\(.*?\)/g, '').split(/[^a-z0-9]+/).filter((w) => w.length > 2);
  let best = '', bs = -1;
  for (const t of files) {
    const f = t.replace(/^File:/i, '');
    if (!/\.(png|svg|jpe?g|webp)$/i.test(f)) continue;
    const n = sq(f.replace(/\.[a-z0-9]+$/i, ''));
    if (!(p && n.includes(p)) && !(words.length && words.every((w) => n.includes(sq(w))))) continue;
    let s = 10;
    if (/darkmode/i.test(f)) s += 6; else if (/allmode/i.test(f)) s += 5; else if (/lightmode/i.test(f)) s += 2; else s += 3;
    if (/logo/i.test(f)) s += 1;
    if (/icon|small|banner|roster|player|jersey|lineup|squad|photo|trophy/i.test(f)) s -= 5;
    // a wide logo with the team name written out does not fit a square tile
    if (/\b(text|full|wordmark|horizontal|name)\b/i.test(f)) s -= 4;
    if (/academy|female|women|\bfe\b/i.test(f) && !/academy|female|women|\bfe\b/i.test(page)) s -= 8;
    if (/champion|winner|\bas\b/i.test(f) || /\.jpe?g$/i.test(f)) s -= 6;
    const y = (f.match(/(19|20)\d\d/g) || []).map(Number);
    if (y.length) s += Math.max(...y) / 10000;
    if (s > bs) { bs = s; best = t; }
  }
  return best;
}
function b64(buf: Uint8Array) {
  let s = '';
  for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
  return btoa(s);
}

Deno.serve(async (req) => {
  const h = cors(req.headers.get('origin'));
  const out = (body: unknown) => new Response(JSON.stringify(body), { headers: { ...h, 'Content-Type': 'application/json' } });
  if (req.method === 'OPTIONS') return new Response('ok', { headers: h });
  try {
    const { pages } = await req.json().catch(() => ({}));
    const want: string[] = [...new Set((Array.isArray(pages) ? pages : []).map((x: unknown) => String(x || '').replace(/_/g, ' ').trim()).filter(Boolean))].slice(0, 20) as string[];
    if (!want.length) return out({ logos: [], missing: [] });
    // 1. the pictures on each team page (following renames)
    const imgs = new Map<string, string[]>(), back = new Map<string, string>();
    want.forEach((w) => back.set(w, w));
    let cont: Record<string, string> = {};
    for (let i = 0; i < 12; i++) {
      const j = await api({ action: 'query', titles: want.join('|'), prop: 'images', imlimit: 'max', redirects: '1', ...cont });
      for (const x of [...(j.query?.normalized || []), ...(j.query?.redirects || [])]) {
        const from = [...back.entries()].find(([, v]) => v === x.from)?.[0] ?? x.from;
        back.set(from, x.to);
      }
      for (const pg of j.query?.pages || []) {
        if (pg.missing) continue;
        const l = imgs.get(pg.title) || [];
        (pg.images || []).forEach((m: { title: string }) => l.push(m.title));
        imgs.set(pg.title, l);
      }
      if (!j.continue) break;
      cont = j.continue;
    }
    // 2. pick the logo of each
    const chosen = new Map<string, string>();
    for (const w of want) { const t = back.get(w) || w, f = pick(t, imgs.get(t) || []); if (f) chosen.set(w, f); }
    const files = [...new Set(chosen.values())];
    const info = new Map<string, { url: string; mime: string }>();
    if (files.length) {
      const j = await api({ action: 'query', titles: files.join('|'), prop: 'imageinfo', iiprop: 'url|mime', iiurlwidth: '600' });
      const norm = new Map<string, string>();
      (j.query?.normalized || []).forEach((x: { from: string; to: string }) => norm.set(x.to, x.from));
      for (const pg of j.query?.pages || []) {
        const ii = pg.imageinfo?.[0];
        if (!ii) continue;
        // a PNG at full size; an SVG drawn as a 600 px PNG
        const svg = /svg/i.test(ii.mime || '');
        info.set(norm.get(pg.title) || pg.title, { url: svg ? ii.thumburl : ii.url, mime: svg ? 'image/png' : ii.mime });
        info.set(pg.title, info.get(norm.get(pg.title) || pg.title)!);
      }
    }
    // 3. the pictures themselves
    const logos: unknown[] = [], missing: string[] = [];
    for (const w of want) {
      const f = chosen.get(w), i = f ? info.get(f) : null;
      if (!i?.url) { missing.push(w); continue; }
      await nap(400);
      const r = await fetch(i.url, { headers: HEAD });
      if (!r.ok) { missing.push(w); continue; }
      const buf = new Uint8Array(await r.arrayBuffer());
      if (buf.length > 3 * 1024 * 1024) { missing.push(w); continue; }
      logos.push({ page: w, file: f, type: i.mime || r.headers.get('content-type') || 'image/png', data: b64(buf) });
    }
    return out({ logos, missing });
  } catch (e) {
    return out({ error: String((e as Error)?.message || e) });
  }
});
