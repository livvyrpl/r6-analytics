-- Liv Analytics, stage 78: the list of replay files for Admin > Default Plans > Storage > Shrink replay files.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- Lists every round's 2D replay file (the newest copy of each round) with its size, in one go, so the site can pack
-- them into the smaller form. It only reads; the site rewrites the files through Supabase Storage. Only the site owner can run it.

create or replace function public.replay_files() returns jsonb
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
  select coalesce(jsonb_agg(jsonb_build_array(name, size) order by name), '[]'::jsonb) into out from x where v = mv;
  return out;
end $$;
revoke execute on function public.replay_files() from public, anon;
grant execute on function public.replay_files() to authenticated;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
