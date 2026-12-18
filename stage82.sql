-- Liv Analytics, stage 82: strat names, and the strat each round ran (scrims and games).
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once (run it again if you ran an
-- earlier copy of this file).
--
-- The Strats page keeps strat names by map, side and site: imported from a strat deck's share link (only the names
-- are taken) or typed in by hand. Importing the same deck again replaces the names it brought in last time. Rounds
-- keep the strat's name, so stats survive a change to the list.

create table if not exists public.strat_plays (
  id uuid primary key default gen_random_uuid(),
  team_id uuid not null references public.teams(id) on delete cascade,
  deck_id uuid,
  from_link text not null default '',
  map text not null check (char_length(btrim(map)) between 1 and 120),
  side text not null check (side in ('attack','defense')),
  site text not null default '' check (char_length(site) <= 120),
  name text not null check (char_length(btrim(name)) between 1 and 120),
  slide int,
  sort int not null default 0,
  created_at timestamptz not null default now()
);
-- for a table made by an earlier copy of this file: names no longer need a saved deck
alter table public.strat_plays alter column deck_id drop not null;
alter table public.strat_plays drop constraint if exists strat_plays_deck;
alter table public.strat_plays add column if not exists from_link text not null default '';
create index if not exists strat_plays_team on public.strat_plays (team_id, map, side);
create index if not exists strat_plays_link on public.strat_plays (team_id, from_link);
drop index if exists public.strat_plays_deck_i;

alter table public.strat_plays enable row level security;
-- this team's members, plus the owner and admins, can see them
drop policy if exists strat_plays_read on public.strat_plays;
create policy strat_plays_read on public.strat_plays for select to authenticated
  using (public.is_staff() or public.is_member_of(team_id));
-- coaches, assistant coaches, the owner and admins change them
drop policy if exists strat_plays_write on public.strat_plays;
create policy strat_plays_write on public.strat_plays for all to authenticated
  using (public.can_edit_schedule(team_id)) with check (public.can_edit_schedule(team_id));

-- the strat our team ran in a round: scrims and games (Match Library)
alter table public.scrim_rounds add column if not exists strat text not null default '';
alter table public.scout_rounds add column if not exists strat text not null default '';

notify pgrst, 'reload schema';
