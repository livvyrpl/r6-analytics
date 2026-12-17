-- Liv Analytics, stage 82: strats read from a strat deck, and the strat each round ran (scrims and games).
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- Each strat deck (Strats page) can be read: its site pages and the strats under each are kept here, one row per
-- strat. Reading the deck again replaces its rows. Rounds keep the strat's name, so stats survive a re-read.

create table if not exists public.strat_plays (
  id uuid primary key default gen_random_uuid(),
  team_id uuid not null references public.teams(id) on delete cascade,
  deck_id uuid not null,
  map text not null check (char_length(btrim(map)) between 1 and 120),
  side text not null check (side in ('attack','defense')),
  site text not null default '' check (char_length(site) <= 120),
  name text not null check (char_length(btrim(name)) between 1 and 120),
  slide int,
  sort int not null default 0,
  created_at timestamptz not null default now(),
  constraint strat_plays_deck foreign key (deck_id, team_id) references public.strats (id, team_id) on delete cascade on update cascade
);
create index if not exists strat_plays_team on public.strat_plays (team_id, map, side);
create index if not exists strat_plays_deck_i on public.strat_plays (deck_id);

alter table public.strat_plays enable row level security;
-- this team's members, plus the owner and admins, can see them (the same people who see the decks)
drop policy if exists strat_plays_read on public.strat_plays;
create policy strat_plays_read on public.strat_plays for select to authenticated
  using (public.is_staff() or public.is_member_of(team_id));
-- coaches, assistant coaches, the owner and admins change them (the same people who change the decks)
drop policy if exists strat_plays_write on public.strat_plays;
create policy strat_plays_write on public.strat_plays for all to authenticated
  using (public.can_edit_schedule(team_id)) with check (public.can_edit_schedule(team_id));

-- the strat our team ran in a round: scrims and games (Match Library)
alter table public.scrim_rounds add column if not exists strat text not null default '';
alter table public.scout_rounds add column if not exists strat text not null default '';

notify pgrst, 'reload schema';
