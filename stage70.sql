-- Liv Analytics, stage 70: the owner shares chosen games with another team.
-- Paste this whole file into Supabase > SQL Editor > Run. Run stage69.sql first. Safe to run more than once.
--
-- Sharing copies the chosen games (score, bans, VOD link, map vetoes, rounds, player numbers and scoreboard) into the other
-- team's library. Anti-Strat notes and coach notes are never copied. What was copied is written down, so a share can be taken back.

create table if not exists public.scout_shares (
  id uuid primary key default gen_random_uuid(),
  source_match_id uuid not null,
  to_team uuid not null references public.teams(id) on delete cascade,
  match_id uuid not null references public.scout_matches(id) on delete cascade,
  about uuid references public.teams(id) on delete set null,
  label text not null default '',
  made boolean not null default false,
  filled jsonb not null default '{}',
  round_ids uuid[] not null default '{}',
  stat_ids uuid[] not null default '{}',
  board_ids uuid[] not null default '{}',
  veto_ids uuid[] not null default '{}',
  created_at timestamptz not null default now(),
  unique (to_team, match_id)
);
create index if not exists scout_shares_source on public.scout_shares (source_match_id);
alter table public.scout_shares enable row level security;
drop policy if exists scout_shares_read on public.scout_shares;
create policy scout_shares_read on public.scout_shares for select to authenticated using (public.is_owner());
revoke insert, update, delete on public.scout_shares from public, anon, authenticated;
grant select on public.scout_shares to authenticated;

-- saves a copy of a row with a new id, whatever columns the table has. Nothing is saved (null) if it is already there.
create or replace function public.share_row(p_tbl text, p_row jsonb) returns uuid
language plpgsql security definer set search_path = public as $$
declare cols text; nid uuid := gen_random_uuid(); got uuid;
begin
  select string_agg(quote_ident(column_name), ',') into cols from information_schema.columns
    where table_schema = 'public' and table_name = p_tbl and is_generated = 'NEVER';
  execute format('insert into public.%I (%s) select %s from jsonb_populate_record(null::public.%I, $1) on conflict do nothing returning id', p_tbl, cols, cols, p_tbl)
    into got using p_row || jsonb_build_object('id', nid, 'created_at', now(), 'updated_at', now());
  return got;
end $$;
revoke execute on function public.share_row(text, jsonb) from public, anon, authenticated;

-- every name a site team goes by, in every library
create or replace function public.share_names(p_team uuid) returns text[] language sql stable security definer set search_path = public as $$
  select coalesce(array_agg(distinct team_core(n)), '{}') from (
    select t.name n from teams t where t.id = p_team
    union select a from teams t, unnest(t.aliases) a where t.id = p_team
    union select s.name from scout_teams s where s.site_team_id = p_team
    union select a from scout_teams s, unnest(s.aliases) a where s.site_team_id = p_team) x where team_core(n) <> ''
$$;
revoke execute on function public.share_names(uuid) from public, anon, authenticated;

-- the games of one team in every library, with how much each copy has
create or replace function public.share_list(p_team uuid) returns jsonb
language plpgsql stable security definer set search_path = public as $$
declare keys text[]; out jsonb;
begin
  if not is_owner() then raise exception 'Only the owner can share games.'; end if;
  keys := share_names(p_team);
  with m as (select x.*, lower(scout_match_ref(x.match_date, x.team, x.opponent, x.map, x.phase)) ref from scout_matches x
      where team_core(x.team) = any (keys) or team_core(x.opponent) = any (keys)),
    r as (select owner_team_id, lower(btrim(match_id)) ref, count(*) n from scout_rounds
      where owner_team_id in (select owner_team_id from m) group by 1, 2),
    s as (select scout_match_id, count(*) n from player_round_stats where scout_match_id in (select id from m) group by 1)
  select jsonb_agg(jsonb_build_object('id', m.id, 'owner', m.owner_team_id, 'date', m.match_date, 'team', m.team, 'opponent', m.opponent, 'map', m.map,
      'phase', m.phase, 'league', m.league, 'score', m.round_score, 'rounds', coalesce(r.n, 0), 'stats', coalesce(s.n, 0), 'replay', m.replay_match_id, 'vod', m.vod_link <> '',
      'copy', exists (select 1 from scout_shares h where h.match_id = m.id and h.made)) order by m.match_date desc, m.created_at)
    into out from m left join r on r.owner_team_id = m.owner_team_id and r.ref = m.ref left join s on s.scout_match_id = m.id;
  return coalesce(out, '[]'::jsonb);
end $$;
revoke execute on function public.share_list(uuid) from public, anon;
grant execute on function public.share_list(uuid) to authenticated;

-- makes sure a team from the other library is on this team's Scouting list, under every name its games use
create or replace function public.share_team(p_from uuid, p_to uuid, p_name text) returns void
language plpgsql security definer set search_path = public as $$
declare s scout_teams; d scout_teams; names text[];
begin
  select * into s from scout_teams where owner_team_id = p_from
    and (team_core(name) = team_core(p_name) or exists (select 1 from unnest(aliases) a where team_core(a) = team_core(p_name))) order by created_at limit 1;
  -- a team is never on its own Scouting list
  if s.site_team_id = p_to or team_core(p_name) = any (share_names(p_to)) then return; end if;
  select * into d from scout_teams where owner_team_id = p_to
    and (site_team_id = s.site_team_id or team_core(name) = team_core(p_name) or exists (select 1 from unnest(aliases) a where team_core(a) = team_core(p_name)))
    order by (site_team_id is not distinct from s.site_team_id) desc, created_at limit 1;
  if d.id is null then
    if s.id is null then
      insert into scout_teams (owner_team_id, name) values (p_to, btrim(p_name)) on conflict do nothing;
      return;
    end if;
    -- the coach notes stay private
    perform share_row('scout_teams', to_jsonb(s) || jsonb_build_object('owner_team_id', p_to, 'coach_notes', ''));
    select * into d from scout_teams where owner_team_id = p_to and name_key = lower(btrim(s.name));
    if d.id is null then return; end if;
  end if;
  names := array_remove(coalesce(s.aliases, '{}') || s.name || p_name, null);
  update scout_teams t set aliases = t.aliases || coalesce((select array_agg(distinct n) from unnest(names) n where btrim(n) <> '' and lower(btrim(n)) <> t.name_key
      and not exists (select 1 from unnest(t.aliases) a where lower(btrim(a)) = lower(btrim(n)))
      -- a name another team on that list already uses is left alone
      and not exists (select 1 from scout_teams o where o.owner_team_id = p_to and o.id <> t.id and o.name_key = lower(btrim(n)))), '{}'),
    players = case when t.players = '{}' then coalesce(s.players, '{}') else t.players end
  where t.id = d.id;
  if s.id is not null then
    update scout_teams t set roster = s.roster where t.id = d.id and coalesce(to_jsonb(t.roster), '[]'::jsonb) in ('[]'::jsonb, 'null'::jsonb);
  end if;
end $$;
revoke execute on function public.share_team(uuid, uuid, text) from public, anon, authenticated;

-- SHARE. A game the other team already has keeps everything it has: only what is missing is added.
create or replace function public.share_games(p_ids uuid[], p_to uuid, p_about uuid) returns jsonb
language plpgsql security definer set search_path = public as $$
declare g scout_matches; e scout_matches; h scout_shares; x jsonb; nid uuid; flip boolean; made boolean; v text; c text; k text; ref text; eref text;
  fill jsonb; rids uuid[]; sids uuid[]; bids uuid[]; vids uuid[]; own text[]; own_src text[]; pair text; out jsonb := '[]'; replay_added boolean;
  r scout_rounds; p player_round_stats; b scout_scoreboard; w scout_vetoes; nrounds integer := 0; team_core_t text;
begin
  if not is_owner() then raise exception 'Only the owner can share games.'; end if;
  if not exists (select 1 from teams where id = p_to) then raise exception 'That team does not exist.'; end if;
  perform set_config('liv.bulk', 'on', true);
  own := share_names(p_to);
  for g in select * from scout_matches where id = any (p_ids) and owner_team_id <> p_to order by match_date loop
    fill := '{}'; rids := '{}'; sids := '{}'; bids := '{}'; vids := '{}'; replay_added := false;
    perform share_team(g.owner_team_id, p_to, g.team);
    perform share_team(g.owner_team_id, p_to, g.opponent);
    pair := scout_pair_key(p_to, g.team, g.opponent);
    ref := lower(scout_match_ref(g.match_date, g.team, g.opponent, g.map, g.phase));
    select * into e from scout_matches y where y.owner_team_id = p_to and (
        (g.replay_match_id <> '' and y.replay_match_id = g.replay_match_id)
        or (y.match_date = g.match_date and map_key(y.map) = map_key(g.map)
          -- two different replays are two different games
          and (g.replay_match_id = '' or y.replay_match_id = '' or y.replay_match_id = g.replay_match_id)
          and scout_pair_key(p_to, y.team, y.opponent) = pair))
      order by (g.replay_match_id <> '' and y.replay_match_id = g.replay_match_id) desc, (lower(y.phase) = lower(g.phase)) desc, y.created_at limit 1;
    if e.id is null then
      nid := share_row('scout_matches', to_jsonb(g) || jsonb_build_object('owner_team_id', p_to, 'scout_team_id', null,
        'our_team_index', case when g.replay_match_id <> '' and team_core(g.team) = any (own) then g.replay_t1_index
                               when g.replay_match_id <> '' and team_core(g.opponent) = any (own) then 1 - g.replay_t1_index end));
      if nid is null then continue; end if;
      select * into e from scout_matches where id = nid;
      made := true; flip := false; replay_added := g.replay_match_id <> '';
    else
      made := false;
      flip := scout_team_key(p_to, e.team) <> scout_team_key(p_to, g.team);
      -- blank bans, VOD and replay are filled in, turned around if their copy has the teams the other way round
      x := jsonb_build_object('our_atk_ban', case when flip then g.opp_atk_ban else g.our_atk_ban end, 'our_def_ban', case when flip then g.opp_def_ban else g.our_def_ban end,
        'opp_atk_ban', case when flip then g.our_atk_ban else g.opp_atk_ban end, 'opp_def_ban', case when flip then g.our_def_ban else g.opp_def_ban end,
        'vod_link', g.vod_link, 'replay_match_id', g.replay_match_id, 'replay_status', case when g.replay_match_id <> '' then g.replay_status else '' end);
      for c, v in select * from jsonb_each_text(x) loop
        if coalesce(v, '') = '' or coalesce(to_jsonb(e) ->> c, '') <> '' then continue; end if;
        fill := fill || jsonb_build_object(c, v);
        execute format('update public.scout_matches set %I = $1 where id = $2', c) using v, e.id;
      end loop;
      if fill ? 'replay_match_id' then
        replay_added := true;
        update scout_matches set replay_t1_index = case when flip then 1 - g.replay_t1_index else g.replay_t1_index end,
          our_team_index = case when team_core(g.team) = any (own) then g.replay_t1_index when team_core(g.opponent) = any (own) then 1 - g.replay_t1_index end
        where id = e.id;
      end if;
      select * into e from scout_matches where id = e.id;
    end if;
    eref := scout_match_ref(e.match_date, e.team, e.opponent, e.map, e.phase);

    -- rounds: only if they have none, so a round is never there twice
    if not exists (select 1 from scout_rounds where owner_team_id = p_to and lower(btrim(match_id)) = lower(eref)) then
      for r in select * from scout_rounds where owner_team_id = g.owner_team_id and lower(btrim(match_id)) = ref loop
        nid := share_row('scout_rounds', to_jsonb(r) || jsonb_build_object('owner_team_id', p_to, 'match_id', eref, 'round_date', e.match_date, 'strat_id', null));
        if nid is not null then rids := rids || nid; nrounds := nrounds + 1; end if;
      end loop;
    end if;
    -- player numbers
    if not exists (select 1 from player_round_stats where owner_team_id = p_to and scout_match_id = e.id) then
      for p in select * from player_round_stats where scout_match_id = g.id loop
        nid := share_row('player_round_stats', to_jsonb(p) || jsonb_build_object('owner_team_id', p_to, 'scout_match_id', e.id, 'user_id', null,
          'match_id', case when lower(btrim(p.match_id)) = ref then eref else p.match_id end, 'match_date', e.match_date,
          'is_our_team', coalesce(team_core(p.team_name) = any (own), false)));
        if nid is not null then sids := sids || nid; end if;
      end loop;
    end if;
    -- scoreboard
    if not exists (select 1 from scout_scoreboard where scout_match_id = e.id) then
      for b in select * from scout_scoreboard where scout_match_id = g.id loop
        nid := share_row('scout_scoreboard', to_jsonb(b) || jsonb_build_object('owner_team_id', p_to, 'scout_match_id', e.id, 'side', case when flip then 3 - b.side else b.side end));
        if nid is not null then bids := bids || nid; end if;
      end loop;
    end if;
    -- map veto of that series
    if not exists (select 1 from scout_vetoes y where y.owner_team_id = p_to and y.veto_date = g.match_date and scout_pair_key(p_to, y.team, y.opponent) = pair) then
      for w in select * from scout_vetoes y where y.owner_team_id = g.owner_team_id and y.veto_date = g.match_date
          and scout_pair_key(p_to, y.team, y.opponent) = pair loop
        nid := share_row('scout_vetoes', to_jsonb(w) || jsonb_build_object('owner_team_id', p_to));
        if nid is not null then vids := vids || nid; end if;
      end loop;
    end if;

    insert into scout_shares as z (source_match_id, to_team, match_id, about, label, made, filled, round_ids, stat_ids, board_ids, veto_ids)
    values (g.id, p_to, e.id, p_about, left(concat_ws(' · ', g.team || ' vs ' || g.opponent, g.map, to_char(g.match_date, 'YYYY-MM-DD')), 300), made, fill, rids, sids, bids, vids)
    on conflict (to_team, match_id) do update set filled = z.filled || excluded.filled, round_ids = z.round_ids || excluded.round_ids,
      stat_ids = z.stat_ids || excluded.stat_ids, board_ids = z.board_ids || excluded.board_ids, veto_ids = z.veto_ids || excluded.veto_ids,
      source_match_id = excluded.source_match_id;
    -- the 2D replay files are copied by the page
    if g.replay_match_id <> '' and e.replay_match_id = g.replay_match_id then
      out := out || jsonb_build_object('from', g.owner_team_id, 'mid', g.replay_match_id);
    end if;
  end loop;
  perform set_config('liv.bulk', '', true);
  return jsonb_build_object('replays', out, 'rounds', nrounds);
end $$;
revoke execute on function public.share_games(uuid[], uuid, uuid) from public, anon;
grant execute on function public.share_games(uuid[], uuid, uuid) to authenticated;

-- STOP SHARING: takes back what the share added, and nothing else
create or replace function public.unshare_games(p_ids uuid[]) returns jsonb
language plpgsql security definer set search_path = public as $$
declare h scout_shares; e scout_matches; c text; v text; out jsonb := '[]';
begin
  if not is_owner() then raise exception 'Only the owner can stop sharing games.'; end if;
  perform set_config('liv.bulk', 'on', true);
  for h in select * from scout_shares where id = any (p_ids) loop
    select * into e from scout_matches where id = h.match_id;
    if e.replay_match_id <> '' and (h.made or h.filled ? 'replay_match_id') then
      out := out || jsonb_build_object('to', h.to_team, 'mid', e.replay_match_id);
    end if;
    delete from scout_rounds where id = any (h.round_ids) and owner_team_id = h.to_team;
    delete from player_round_stats where id = any (h.stat_ids) and owner_team_id = h.to_team;
    delete from scout_scoreboard where id = any (h.board_ids) and owner_team_id = h.to_team;
    -- a series has one veto: it stays while another game of that series is still shared
    if exists (select 1 from scout_shares o join scout_matches y on y.id = o.match_id where o.to_team = h.to_team and o.id <> h.id and not (o.id = any (p_ids))
        and y.match_date = e.match_date and scout_pair_key(h.to_team, y.team, y.opponent) = scout_pair_key(h.to_team, e.team, e.opponent)) then
      update scout_shares set veto_ids = veto_ids || h.veto_ids where id = (select o.id from scout_shares o join scout_matches y on y.id = o.match_id
        where o.to_team = h.to_team and o.id <> h.id and not (o.id = any (p_ids)) and y.match_date = e.match_date
          and scout_pair_key(h.to_team, y.team, y.opponent) = scout_pair_key(h.to_team, e.team, e.opponent) limit 1);
    else
      delete from scout_vetoes where id = any (h.veto_ids) and owner_team_id = h.to_team;
    end if;
    if h.made then
      delete from scout_matches where id = h.match_id and owner_team_id = h.to_team;
    else
      for c, v in select * from jsonb_each_text(h.filled) loop
        -- something they changed since is theirs
        execute format('update public.scout_matches set %I = '''' where id = $1 and %I = $2', c, c) using h.match_id, v;
      end loop;
      if h.filled ? 'replay_match_id' then
        update scout_matches set replay_t1_index = null, our_team_index = null where id = h.match_id and replay_match_id = '';
      end if;
      delete from scout_shares where id = h.id;
    end if;
  end loop;
  perform set_config('liv.bulk', '', true);
  return out;
end $$;
revoke execute on function public.unshare_games(uuid[]) from public, anon;
grant execute on function public.unshare_games(uuid[]) to authenticated;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
