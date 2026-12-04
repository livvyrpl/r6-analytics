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
async function api(params: Record<string, string>, base = API) {
  const wait = last + 2100 - Date.now();
  if (wait > 0) await nap(wait);
  last = Date.now();
  const r = await fetch(base + '?' + new URLSearchParams({ format: 'json', formatversion: '2', ...params }), { headers: HEAD });
  if (!r.ok) throw new Error('Liquipedia answered ' + r.status);
  return await r.json();
}
const sq = (s: string) => s.toLowerCase().normalize('NFKD').replace(/[^a-z0-9]/g, '');
// a team's name without the usual extra words, to match a picture to a team with no page: "NineFly Esports darkmode.png" -> "ninefly"
const core = (s: string) => sq(s.replace(/^File:/i, '').replace(/\.[a-z0-9]+$/i, '').replace(/_/g, ' ')
  .replace(/\b(allmode|darkmode|lightmode|full|logo|std|icon|(19|20)\d\d)\b/gi, ' ').replace(/\b(esports?|gaming|team|club|gg|r6)\b/gi, ' '));
const COMMONS = 'https://liquipedia.net/commons/api.php';

// the logo's own name from the picture in the team's info box: "FURIA Esports full darkmode.png" -> "furiaesports"
const stem = (f: string) => sq(f.replace(/^File:/i, '').replace(/\.[a-z0-9]+$/i, '').replace(/\b(full|text|wordmark|horizontal|logo|allmode|darkmode|lightmode|std|icon|(19|20)\d\d)\b/gi, ' '));
// the team's own logo among the pictures on its page: named after the team (or like the info box picture),
// the square logo before the one with the name written out, dark-mode version first, newest year first
function pick(page: string, files: string[], box: string[] = []) {
  const p = sq(page.replace(/\(.*?\)/g, '')), words = page.toLowerCase().replace(/\(.*?\)/g, '').split(/[^a-z0-9]+/).filter((w) => w.length > 2);
  const stems = box.map(stem).filter((x) => x.length > 1), inBox = new Set(box.map((x) => sq(x.replace(/^File:/i, ''))));
  // the info box pictures count even when the page's picture list leaves them out
  const all = [...new Set([...files, ...box.map((x) => 'File:' + x.replace(/^File:/i, ''))])];
  let best = '', bs = -1;
  for (const t of all) {
    const f = t.replace(/^File:/i, '');
    if (!/\.(png|svg|jpe?g|webp)$/i.test(f)) continue;
    const n = sq(f.replace(/\.[a-z0-9]+$/i, '')), box1 = inBox.has(sq(f));
    if (!box1 && !(p && n.includes(p)) && !(words.length && words.every((w) => n.includes(sq(w)))) && !stems.some((x) => n.startsWith(x))) continue;
    let s = 10;
    if (box1) s += 2;
    if (/notext/i.test(f)) s += 4;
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
    // 1. each team page (following renames) and the picture in its info box
    const back = new Map<string, string>(), box = new Map<string, string[]>();
    const look = async (titles: Map<string, string>) => {
      const j = await api({ action: 'query', titles: [...titles.keys()].join('|'), prop: 'revisions', rvprop: 'content', rvslots: 'main', redirects: '1' });
      const to = new Map<string, string>();
      for (const x of [...(j.query?.normalized || []), ...(j.query?.redirects || [])]) to.set(x.from, to.get(x.to) ?? x.to);
      const fin = (t: string) => { let x = t; for (let i = 0; i < 4 && to.has(x); i++) x = to.get(x)!; return x; };
      const found = new Set<string>();
      for (const pg of j.query?.pages || []) {
        if (pg.missing) continue;
        found.add(pg.title);
        const c = String(pg.revisions?.[0]?.slots?.main?.content || '');
        const get = (k: string) => (c.match(new RegExp('^\\s*\\|\\s*' + k + '\\s*=\\s*([^|\\n}]+)', 'im'))?.[1] || '').trim();
        box.set(pg.title, [get('imagedark'), get('image'), get('imagelight')].filter(Boolean));
      }
      for (const [t, w] of titles) { const f = fin(t); if (found.has(f) && !back.has(w)) back.set(w, f); }
    };
    await look(new Map(want.map((w) => [w, w])));
    // a page not found: the same name in capitals or with each word capitalised (Tyloo -> TYLOO)
    const retry = new Map<string, string>();
    for (const w of want) {
      if (back.has(w)) continue;
      for (const v of [w.toUpperCase(), w.replace(/\b\w/g, (c) => c.toUpperCase()), w.charAt(0).toUpperCase() + w.slice(1).toLowerCase()]) if (v !== w && !retry.has(v)) retry.set(v, w);
    }
    if (retry.size) await look(retry);
    // still not found: Liquipedia's search, taking only a page with the same name apart from capitals and spaces (Edward Gaming -> EDward Gaming)
    const hits = new Map<string, string>();
    for (const w of want.filter((x) => !back.has(x)).slice(0, 6)) {
      const j = await api({ action: 'query', list: 'search', srsearch: w, srnamespace: '0', srlimit: '5' });
      const t = (j.query?.search || []).map((x: { title: string }) => x.title).find((t: string) => sq(t) === sq(w));
      if (t) hits.set(t, w);
    }
    if (hits.size) await look(hits);
    // the pictures on each page found
    const pagesFound = [...new Set(back.values())], imgs = new Map<string, string[]>();
    let cont: Record<string, string> = {};
    for (let i = 0; i < 12 && pagesFound.length; i++) {
      const j = await api({ action: 'query', titles: pagesFound.join('|'), prop: 'images', imlimit: 'max', ...cont });
      for (const pg of j.query?.pages || []) {
        const l = imgs.get(pg.title) || [];
        (pg.images || []).forEach((m: { title: string }) => l.push(m.title));
        imgs.set(pg.title, l);
      }
      if (!j.continue) break;
      cont = j.continue;
    }
    // 2. pick the logo of each
    const chosen = new Map<string, string>();
    for (const w of want) { const t = back.get(w); if (!t) continue; const f = pick(t, imgs.get(t) || [], box.get(t) || []); if (f) chosen.set(w, f); }
    // a team with no page (or no logo on it): Liquipedia's shared picture library, a logo named exactly like the team
    const fromCommons = new Set<string>();
    for (const w of want.filter((x) => !chosen.has(x)).slice(0, 8)) {
      const c = core(w);
      if (c.length < 3) continue;
      // the name without Team / Esports / Gaming around it ("No Pressure", "NineFly", "Cholos")
      const base = w.replace(/^\s*team\s+/i, '').replace(/\s+(esports?|gaming|club|gg|r6)\s*$/i, '').trim() || w, pre = base.charAt(0).toUpperCase() + base.slice(1);
      const j = await api({ action: 'query', list: 'allimages', aiprefix: pre.replace(/ /g, '_'), ailimit: '100' }, COMMONS);
      const files = (j.query?.allimages || []).map((x: { name: string }) => x.name.replace(/_/g, ' ')).filter((f: string) => core(f) === c);
      const f = pick(w, [], files);
      if (f) { chosen.set(w, f); fromCommons.add(w); }
    }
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
      logos.push({ page: w, title: fromCommons.has(w) ? '' : back.get(w) || '', file: f, type: i.mime || r.headers.get('content-type') || 'image/png', data: b64(buf) });
    }
    return out({ logos, missing });
  } catch (e) {
    return out({ error: String((e as Error)?.message || e) });
  }
});
