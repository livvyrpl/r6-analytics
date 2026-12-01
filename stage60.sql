-- Liv Analytics, stage 60: rounds and stats for scrims, and Player / Staff on the roster.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage5.sql (scrim maps) and stage9.sql (roster) first. This file is safe to run more than once.

-- one row per round of a scrim map: side, who won, site, each slot's operator, and who got the opening kill and died first
create table if not exists public.scrim_rounds (
  id uuid primary key default gen_random_uuid(),
  scrim_id uuid not null,
  team_id uuid not null references public.teams(id) on delete cascade,
  map text not null check (char_length(btrim(map)) between 1 and 120),
  round_number smallint not null check (round_number between 1 and 99),
  side text not null default '' check (side in ('', 'attack', 'defense')),
  result text not null default '' check (result in ('', 'W', 'L')),
  site text not null default '' check (char_length(site) <= 120),
  our_ops text[] not null default '{}' check (cardinality(our_ops) <= 5),
  their_ops text[] not null default '{}' check (cardinality(their_ops) <= 5),
  opening_kill text not null default '' check (char_length(opening_kill) <= 60),
  opening_death text not null default '' check (char_length(opening_death) <= 60),
  created_at timestamptz not null default now(),
  unique (scrim_id, map, round_number),
  -- a round belongs to the same team as its scrim, and goes when the scrim is deleted
  constraint scrim_rounds_same_team foreign key (scrim_id, team_id)
    references public.scrims (id, team_id) on delete cascade on update cascade
);
create index if not exists scrim_rounds_team on public.scrim_rounds (team_id);
create index if not exists scrim_rounds_scrim on public.scrim_rounds (scrim_id);

alter table public.scrim_rounds enable row level security;
-- same rule as the scrim maps: this team's coaches, assistant coaches and analysts, plus the owner and admins
drop policy if exists scrim_rounds_read on public.scrim_rounds;
create policy scrim_rounds_read on public.scrim_rounds for select to authenticated
  using (public.can_see_scrims(team_id));
drop policy if exists scrim_rounds_write on public.scrim_rounds;
create policy scrim_rounds_write on public.scrim_rounds for all to authenticated
  using (public.can_edit_scrims(team_id)) with check (public.can_edit_scrims(team_id));
grant select, insert, update, delete on public.scrim_rounds to authenticated;

-- each scrim map remembers which player is in which column, and an optional scoreboard
alter table public.scrim_map_results
  add column if not exists our_players text[] not null default '{}',
  add column if not exists their_players text[] not null default '{}',
  add column if not exists scoreboard jsonb;

-- roster names are players, ex-players or staff; staff are not offered when filling in rounds
alter table public.team_roster
  add column if not exists kind text not null default 'player';
alter table public.team_roster drop constraint if exists team_roster_kind;
alter table public.team_roster add constraint team_roster_kind check (kind in ('player', 'ex', 'staff'));

-- tell Supabase to pick up the changes straight away
notify pgrst, 'reload schema';
