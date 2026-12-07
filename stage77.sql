-- Liv Analytics, stage 77: a fast scan for Admin > Default Plans > Storage.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- Lists the older copies of each round's 2D replay file (R01.json.gz, R01-v12.json.gz… when a newer R01-v13.json.gz is
-- there) in one go, instead of asking for every game's folder one at a time. It only reads; the site removes the files
-- through Supabase Storage after you confirm. Only the site owner can run it.

create or replace function public.old_replay_copies() returns jsonb
language plpgsql stable security definer set search_path = public, storage as $$
declare out jsonb;
begin
  if not public.is_owner() then raise exception 'Only the site owner can scan storage.'; end if;
  with f as (
    select o.name,
      coalesce((o.metadata->>'size')::bigint, 0) as size,
      regexp_replace(o.name, '(-v[0-9]+)?\.json\.gz$', '') as base,
      coalesce((regexp_match(o.name, '-v([0-9]+)\.json\.gz$'))[1]::int, 1) as v
    from storage.objects o
    where o.bucket_id = 'replays' and o.name ~ '/R[0-9]+(-v[0-9]+)?\.json\.gz$'
  ), x as (select f.*, max(v) over (partition by base) as mv from f)
  select jsonb_build_object(
    'games', (select count(distinct regexp_replace(name, '/[^/]+$', '')) from x),
    'keep', count(*) filter (where v = mv),
    'keep_bytes', coalesce(sum(size) filter (where v = mv), 0),
    'old', coalesce(jsonb_agg(jsonb_build_array(name, size)) filter (where v < mv), '[]'::jsonb)
  ) into out from x;
  return out;
end $$;
revoke execute on function public.old_replay_copies() from public, anon;
grant execute on function public.old_replay_copies() to authenticated;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
