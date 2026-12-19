// Liv Analytics: read the strat names in a strat deck. Paste this whole file into a Supabase Edge Function named strat-deck.
// Supabase provides SUPABASE_URL and SUPABASE_ANON_KEY by itself. No keys belong in this file.
// The deck must be shared as "Anyone with the link can view". Google gives it as a PowerPoint file; only its slide
// text is read (each text box with its size, and how many pictures a slide has), so the site can pick out the site
// names and strat names. Nothing else from the deck is kept.
import { createClient } from 'npm:@supabase/supabase-js@2';
import { unzipSync, strFromU8 } from 'npm:fflate@0.8.2';

const ORIGINS = ['https://livanalytics.xyz', 'https://www.livanalytics.xyz', 'https://livvyrpl.github.io'];
const MAX = 80 * 1024 * 1024; // a bigger deck is refused

const unesc = s => String(s || '').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&apos;|&#39;/g, "'").replace(/&amp;/g, '&');
// one slide: its text boxes (text, biggest font size in points, placeholder type) and how many pictures it has
function slide(xml) {
  const texts = [];
  for (const m of xml.matchAll(/<p:sp(?:\s[^>]*)?>([\s\S]*?)<\/p:sp>/g)) {
    const sp = m[1], paras = [...sp.matchAll(/<a:p(?:\s[^>]*)?>([\s\S]*?)<\/a:p>/g)].map(p => [...p[1].matchAll(/<a:t(?:\s[^>]*)?>([\s\S]*?)<\/a:t>/g)].map(t => unesc(t[1])).join('')).map(t => t.trim()).filter(Boolean);
    if (!paras.length) continue;
    const sz = Math.max(0, ...[...sp.matchAll(/\bsz="(\d+)"/g)].map(x => +x[1] / 100));
    texts.push({ t: paras.join('\n').slice(0, 300), sz: sz || null, ph: /<p:ph[^>]*type="(title|ctrTitle)"/.exec(sp)?.[1] || '' });
  }
  // text in a table: each cell counts as a text box
  for (const m of xml.matchAll(/<a:tc(?:\s[^>]*)?>([\s\S]*?)<\/a:tc>/g)) {
    const paras = [...m[1].matchAll(/<a:p(?:\s[^>]*)?>([\s\S]*?)<\/a:p>/g)].map(p => [...p[1].matchAll(/<a:t(?:\s[^>]*)?>([\s\S]*?)<\/a:t>/g)].map(t => unesc(t[1])).join('').trim()).filter(Boolean);
    const sz = Math.max(0, ...[...m[1].matchAll(/\bsz="(\d+)"/g)].map(x => +x[1] / 100));
    if (paras.length) texts.push({ t: paras.join('\n').slice(0, 300), sz: sz || null, ph: '' });
  }
  return { texts, pics: (xml.match(/<a:blip\b/g) || []).length, hidden: /<p:sld\b[^>]*\bshow="0"/.test(xml) };
}
async function readDeck(id) {
  const r = await fetch(`https://docs.google.com/presentation/d/${id}/export/pptx`, { redirect: 'follow' });
  if (r.status === 401 || r.status === 403 || r.status === 404 || /text\/html/.test(r.headers.get('content-type') || ''))
    throw new Error('Google would not give out this deck. In Google Slides click Share and set General access to "Anyone with the link" (Viewer), then try again.');
  if (!r.ok) throw new Error(`Google answered ${r.status} for this deck. Try again in a minute.`);
  const buf = new Uint8Array(await r.arrayBuffer());
  if (buf.length > MAX) throw new Error('This deck is too big to read (over 80 MB).');
  const files = unzipSync(buf, { filter: f => /^(docProps\/core\.xml|ppt\/(presentation\.xml|_rels\/presentation\.xml\.rels|slides\/slide\d+\.xml))$/.test(f.name) });
  const txt = n => files[n] ? strFromU8(files[n]) : '';
  const rels = new Map([...txt('ppt/_rels/presentation.xml.rels').matchAll(/<Relationship\b[^>]*?Id="([^"]+)"[^>]*?Target="([^"]+)"/g)].map(m => [m[1], 'ppt/' + m[2].replace(/^\/?ppt\//, '')]));
  // the slide order is the presentation's list, not the file numbers
  const order = [...txt('ppt/presentation.xml').matchAll(/<p:sldId\b[^>]*?r:id="([^"]+)"/g)].map(m => rels.get(m[1])).filter(Boolean);
  const slides = order.map((f, i) => ({ n: i + 1, ...slide(txt(f)) }));
  const title = /<dc:title>([\s\S]*?)<\/dc:title>/.exec(txt('docProps/core.xml'))?.[1] || '';
  return { slides, title: unesc(title) };
}

const cors = req => { const o = req.headers.get('origin') || ''; return { 'Access-Control-Allow-Origin': ORIGINS.includes(o) ? o : ORIGINS[0], 'Access-Control-Allow-Headers': 'authorization, x-client-info, apikey, content-type', 'Access-Control-Allow-Methods': 'POST, OPTIONS', Vary: 'Origin' }; };
Deno.serve(async req => {
  const headers = { ...cors(req), 'Content-Type': 'application/json' }, send = (o, status = 200) => new Response(JSON.stringify(o), { status, headers });
  if (req.method === 'OPTIONS') return new Response('ok', { headers });
  try {
    const body = await req.json(), auth = req.headers.get('Authorization') || '';
    if (!/^[0-9a-f-]{36}$/i.test(body.team_id || '')) return send({ error: 'No team selected.' }, 400);
    if (!/^[A-Za-z0-9_-]{10,}$/.test(body.deck || '')) return send({ error: 'That is not a Google Slides link.' }, 400);
    // the signed-in person must be able to edit this team's strats (coaches, assistant coaches, the owner and admins)
    const user = createClient(Deno.env.get('SUPABASE_URL'), Deno.env.get('SUPABASE_ANON_KEY'), { global: { headers: { Authorization: auth } } });
    const who = await user.auth.getUser(auth.replace(/^Bearer\s+/i, ''));
    if (who.error || !who.data?.user) return send({ error: 'Please sign in again.' }, 401);
    const can = await user.rpc('can_edit_schedule', { t: body.team_id });
    if (can.error || can.data !== true) return send({ error: 'Only coaches can read strat decks for this team.' }, 403);
    return send(await readDeck(body.deck));
  } catch (e) {
    return send({ error: String(e?.message || e) }, 500);
  }
});
