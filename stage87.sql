-- Liv Analytics, stage 87: who entered each game, scrim and round, and moving a person (with what they entered) to another team.
-- Paste this whole file into Supabase > SQL Editor > Run. It is safe to run more than once.
--
-- 1. From now on every new game, round, veto, scrim and player row saves who entered it (entered_by).
--    Rows saved before this file was run stay with the team they are on: nobody is recorded for them.
-- 2. team_move(): Manage users > Move to another team. The person's games go to the new team, their scrims become
--    games of the old team in the new team's library, and they leave the old team. Everything is kept in team_moves
--    so team_move_undo() can put it back.

-- 1. who entered it. The column is added first and given its default after, so rows that are already there stay empty.
do $$ declare t text; begin
  foreach t in array array['scout_matches','scout_rounds','scout_vetoes','scout_scoreboard','scrims','scrim_rounds','scrim_map_results','player_round_stats'] loop
    execute format('alter table public.%I add column if not exists entered_by uuid', t);
    execute format('alter table public.%I alter column entered_by set default auth.uid()', t);
    execute format('create index if not exists %I on public.%I (entered_by) where entered_by is not null', t || '_entered_by', t);
  end loop;
end $$;

-- 2. one row per move, with everything needed to undo it
create table if not exists public.team_moves (
  id uuid primary key default gen_random_uuid(),
  user_id uuid not null references public.profiles(id) on delete cascade,
  from_team uuid not null references public.teams(id) on delete cascade,
  to_team uuid not null references public.teams(id) on delete cascade,
  moved_by uuid default auth.uid(),
  at timestamptz not null default now(),
  undone_at timestamptz,
  summary jsonb not null default '{}'::jsonb,
  data jsonb not null default '{}'::jsonb
);
create index if not exists team_moves_user on public.team_moves (user_id, at desc);
alter table public.team_moves enable row level security;
drop policy if exists team_moves_read on public.team_moves;
create policy team_moves_read on public.team_moves for select to authenticated using (public.is_staff());
-- written only by the functions below

-- inserts rows given as JSON (only the columns the first row has), optionally skipping ones that are already there
create or replace function public._tm_put(t text, rows jsonb, skip boolean default false) returns setof jsonb
language plpgsql set search_path = public as $$
declare c text;
begin
  if rows is null or jsonb_typeof(rows) <> 'array' or jsonb_array_length(rows) = 0 then return; end if;
  select string_agg(quote_ident(column_name), ',' order by ordinal_position) into c from information_schema.columns
   where table_schema = 'public' and table_name = t and is_generated = 'NEVER' and identity_generation is null and (rows -> 0) ? column_name;
  return query execute format('insert into public.%I as z (%s) select %s from jsonb_populate_recordset(null::public.%I, $1) %s returning to_jsonb(z.*)',
    t, c, c, t, case when skip then 'on conflict do nothing' else '' end) using rows;
end $$;
revoke all on function public._tm_put(text, jsonb, boolean) from public, anon, authenticated;

-- p_rounds: {round id: game id, ...} for the person's games (the site works out which rounds belong to which game)
-- p_new: {matches, rounds, prs}: their scrims turned into games, made by the site; rounds and prs carry _g, their game's id
create or replace function public.team_move(p_user uuid, p_from uuid, p_to uuid, p_rounds jsonb, p_scrims uuid[], p_new jsonb)
returns jsonb language plpgsql security definer set search_path = public as $$
declare
  rl text[]; had_to boolean; old_name text; mid uuid; g uuid[]; skipped int; rd uuid[]; pr uuid[]; sb uuid[]; v uuid[]; s uuid[];
  snap jsonb; nm uuid[]; nr uuid[]; np uuid[]; ro jsonb; ro_new uuid; ro_link uuid; st uuid; dn text; summ jsonb;
begin
  if not public.is_staff() then raise exception 'Only the owner and admins can move a person to another team.'; end if;
  if p_from = p_to then raise exception 'Pick a different team.'; end if;
  select roles into rl from team_members where team_id = p_from and user_id = p_user;
  if not found then raise exception 'This person is not on that team any more.'; end if;
  select name into old_name from teams where id = p_from;
  if not exists (select 1 from teams where id = p_to) then raise exception 'That team does not exist.'; end if;

  -- their games, unless the new team already has the same game (those stay where they are)
  select coalesce(array_agg(m.id), '{}') into g from scout_matches m where m.owner_team_id = p_from and m.entered_by = p_user
    and not exists (select 1 from scout_matches x where x.owner_team_id = p_to and x.match_date = m.match_date and x.dedupe_key = m.dedupe_key);
  select count(*) into skipped from scout_matches m where m.owner_team_id = p_from and m.entered_by = p_user and not (m.id = any(g));
  with u as (update scout_rounds r set owner_team_id = p_to
      where r.owner_team_id = p_from and r.id in (select e.key::uuid from jsonb_each_text(coalesce(p_rounds, '{}')) e where e.value::uuid = any(g))
        and not exists (select 1 from scout_rounds x where x.owner_team_id = p_to and x.round_number = r.round_number and x.dedupe_key = r.dedupe_key)
      returning r.id) select coalesce(array_agg(id), '{}') into rd from u;
  with u as (update scout_matches set owner_team_id = p_to where id = any(g) returning id) select coalesce(array_agg(id), '{}') into g from u;
  with u as (update player_round_stats p set owner_team_id = p_to where p.scout_match_id = any(g) and p.owner_team_id = p_from
        and not exists (select 1 from player_round_stats x where x.owner_team_id = p_to and x.match_id = p.match_id and x.round_number = p.round_number and x.player_key = p.player_key)
      returning p.id) select coalesce(array_agg(id), '{}') into pr from u;
  with u as (update scout_scoreboard b set owner_team_id = p_to where b.scout_match_id = any(g) and b.owner_team_id = p_from returning b.scout_match_id)
    select coalesce(array_agg(distinct scout_match_id), '{}') into sb from u;
  with u as (update scout_vetoes w set owner_team_id = p_to where w.owner_team_id = p_from and w.entered_by = p_user
        and not exists (select 1 from scout_vetoes x where x.owner_team_id = p_to and x.veto_date = w.veto_date and x.dedupe_key = w.dedupe_key)
      returning w.id) select coalesce(array_agg(id), '{}') into v from u;

  -- their scrims: kept whole for undo, the games made from them go in, then the scrims leave the old team
  select coalesce(array_agg(id), '{}') into s from scrims where team_id = p_from and entered_by = p_user and id = any(coalesce(p_scrims, '{}'));
  snap := jsonb_build_object(
    'scrims', (select coalesce(jsonb_agg(to_jsonb(x)), '[]') from scrims x where id = any(s)),
    'scrim_map_results', (select coalesce(jsonb_agg(to_jsonb(x)), '[]') from scrim_map_results x where scrim_id = any(s)),
    'scrim_rounds', (select coalesce(jsonb_agg(to_jsonb(x)), '[]') from scrim_rounds x where scrim_id = any(s)),
    'scrim_player_notes', (select coalesce(jsonb_agg(to_jsonb(x)), '[]') from scrim_player_notes x where scrim_id = any(s)),
    'scrim_vod_notes', (select coalesce(jsonb_agg(to_jsonb(x)), '[]') from scrim_vod_notes x where scrim_id = any(s)));
  select coalesce(array_agg((j ->> 'id')::uuid), '{}') into nm from public._tm_put('scout_matches',
    (select coalesce(jsonb_agg(e), '[]') from jsonb_array_elements(coalesce(p_new -> 'matches', '[]')) e where (e ->> 'owner_team_id')::uuid = p_to), true) j;
  select coalesce(array_agg((j ->> 'id')::uuid), '{}') into nr from public._tm_put('scout_rounds',
    (select coalesce(jsonb_agg(e - '_g'), '[]') from jsonb_array_elements(coalesce(p_new -> 'rounds', '[]')) e where (e ->> '_g')::uuid = any(nm) and (e ->> 'owner_team_id')::uuid = p_to), true) j;
  select coalesce(array_agg((j ->> 'id')::uuid), '{}') into np from public._tm_put('player_round_stats',
    (select coalesce(jsonb_agg(e - '_g'), '[]') from jsonb_array_elements(coalesce(p_new -> 'prs', '[]')) e where (e ->> 'scout_match_id')::uuid = any(nm) and (e ->> 'owner_team_id')::uuid = p_to), true) j;
  delete from scrims where id = any(s);

  -- the old team shows up in the new team's Scouting, as a team they have games of
  if cardinality(g) + cardinality(nm) > 0 and old_name is not null then
    insert into scout_teams (owner_team_id, name) values (p_to, old_name) on conflict do nothing returning id into st;
  end if;

  -- the person: off the old team (an ex-player on its roster), on the new one with the same roles and roster name
  had_to := exists (select 1 from team_members where team_id = p_to and user_id = p_user);
  if not had_to then insert into team_members (team_id, user_id, roles) values (p_to, p_user, rl); end if;
  delete from team_members where team_id = p_from and user_id = p_user;
  -- every roster name linked to them on the old team (the first one is the name they get on the new team)
  select jsonb_agg(to_jsonb(x) order by x.created_at) into ro from team_roster x where team_id = p_from and linked_user_id = p_user;
  update team_roster set kind = 'ex', linked_user_id = null where team_id = p_from and linked_user_id = p_user;
  if not exists (select 1 from team_roster where team_id = p_to and linked_user_id = p_user) then
    select coalesce(ro -> 0 ->> 'name', nullif(btrim(display_name), ''), 'Player') into dn from profiles where id = p_user;
    insert into team_roster (team_id, name, linked_user_id, kind) values (p_to, left(dn, 60), p_user, coalesce(nullif(ro -> 0 ->> 'kind', 'ex'), 'player'))
      on conflict do nothing returning id into ro_new;
    if ro_new is null then
      update team_roster set linked_user_id = p_user where team_id = p_to and name_key = lower(btrim(left(dn, 60))) and linked_user_id is null returning id into ro_link;
    end if;
  end if;

  summ := jsonb_build_object('games', cardinality(g), 'rounds', cardinality(rd), 'vetoes', cardinality(v), 'scrims', cardinality(s), 'scrim_maps', cardinality(nm), 'left', skipped);
  insert into team_moves (user_id, from_team, to_team, summary, data) values (p_user, p_from, p_to, summ, jsonb_build_object(
    'games', g, 'rounds', rd, 'prs', pr, 'boards', sb, 'vetoes', v, 'new_matches', nm, 'new_rounds', nr, 'new_prs', np, 'scrims', snap,
    'roles', rl, 'had_to', had_to, 'roster_old', ro, 'roster_new', ro_new, 'roster_link', ro_link, 'scout_team', st)) returning id into mid;
  return summ || jsonb_build_object('id', mid);
end $$;
revoke all on function public.team_move(uuid, uuid, uuid, jsonb, uuid[], jsonb) from public, anon;
grant execute on function public.team_move(uuid, uuid, uuid, jsonb, uuid[], jsonb) to authenticated;

-- puts a move back: the games return, the games made from scrims go and the scrims come back, the person returns to the old team
create or replace function public.team_move_undo(p_id uuid) returns jsonb language plpgsql security definer set search_path = public as $$
declare m team_moves; d jsonb; ids uuid[];
begin
  if not public.is_staff() then raise exception 'Only the owner and admins can undo a move.'; end if;
  select * into m from team_moves where id = p_id for update;
  if not found then raise exception 'That move is not saved.'; end if;
  if m.undone_at is not null then raise exception 'That move was already undone.'; end if;
  d := m.data;
  delete from scout_matches where id in (select jsonb_array_elements_text(coalesce(d -> 'new_matches', '[]'))::uuid);
  delete from scout_rounds where id in (select jsonb_array_elements_text(coalesce(d -> 'new_rounds', '[]'))::uuid);
  update scout_matches set owner_team_id = m.from_team where owner_team_id = m.to_team and id in (select jsonb_array_elements_text(coalesce(d -> 'games', '[]'))::uuid);
  update scout_rounds set owner_team_id = m.from_team where owner_team_id = m.to_team and id in (select jsonb_array_elements_text(coalesce(d -> 'rounds', '[]'))::uuid);
  update player_round_stats set owner_team_id = m.from_team where owner_team_id = m.to_team and id in (select jsonb_array_elements_text(coalesce(d -> 'prs', '[]'))::uuid);
  update scout_scoreboard set owner_team_id = m.from_team where owner_team_id = m.to_team and scout_match_id in (select jsonb_array_elements_text(coalesce(d -> 'boards', '[]'))::uuid);
  update scout_vetoes set owner_team_id = m.from_team where owner_team_id = m.to_team and id in (select jsonb_array_elements_text(coalesce(d -> 'vetoes', '[]'))::uuid);
  perform public._tm_put('scrims', d -> 'scrims' -> 'scrims', true);
  perform public._tm_put('scrim_map_results', d -> 'scrims' -> 'scrim_map_results', true);
  perform public._tm_put('scrim_rounds', d -> 'scrims' -> 'scrim_rounds', true);
  perform public._tm_put('scrim_player_notes', d -> 'scrims' -> 'scrim_player_notes', true);
  perform public._tm_put('scrim_vod_notes', d -> 'scrims' -> 'scrim_vod_notes', true);
  insert into team_members (team_id, user_id, roles) select m.from_team, m.user_id, array(select jsonb_array_elements_text(coalesce(d -> 'roles', '[]')))
    on conflict (team_id, user_id) do update set roles = excluded.roles;
  if not coalesce((d ->> 'had_to')::boolean, false) then delete from team_members where team_id = m.to_team and user_id = m.user_id; end if;
  if jsonb_typeof(d -> 'roster_old') = 'array' then
    update team_roster t set kind = o ->> 'kind', linked_user_id = (o ->> 'linked_user_id')::uuid from jsonb_array_elements(d -> 'roster_old') o where t.id = (o ->> 'id')::uuid;
  end if;
  if d ->> 'roster_new' is not null then delete from team_roster where id = (d ->> 'roster_new')::uuid; end if;
  if d ->> 'roster_link' is not null then update team_roster set linked_user_id = null where id = (d ->> 'roster_link')::uuid; end if;
  if d ->> 'scout_team' is not null then delete from scout_teams where id = (d ->> 'scout_team')::uuid; end if;
  update team_moves set undone_at = now() where id = p_id;
  return m.summary;
end $$;
revoke all on function public.team_move_undo(uuid) from public, anon;
grant execute on function public.team_move_undo(uuid) to authenticated;

-- 3. Scouting settings: show only Tier 1 teams on the Scouting page (the others stay saved and keep counting everywhere else)
alter table public.scout_settings add column if not exists t1_only boolean not null default false;
