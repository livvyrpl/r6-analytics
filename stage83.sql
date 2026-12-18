-- Liv Analytics, stage 83: notes on strats, general and per round.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once. Run stage82.sql first.
--
-- A note belongs to a strat (its map, side and name). round_key is empty for a general note about the strat, or
-- names one round the strat was run in (a scrim round or a game round), for a note about that round.

create table if not exists public.strat_notes (
  id uuid primary key default gen_random_uuid(),
  team_id uuid not null references public.teams(id) on delete cascade,
  map text not null check (char_length(btrim(map)) between 1 and 120),
  side text not null check (side in ('attack','defense')),
  strat text not null check (char_length(btrim(strat)) between 1 and 120),
  round_key text not null default '' check (char_length(round_key) <= 200),
  body text not null check (char_length(btrim(body)) between 1 and 2000),
  author uuid default auth.uid() references public.profiles(id) on delete set null,
  author_name text not null default '' check (char_length(author_name) <= 120),
  created_at timestamptz not null default now()
);
create index if not exists strat_notes_team on public.strat_notes (team_id, map, side, strat);

alter table public.strat_notes enable row level security;
-- this team's members, plus the owner and admins, can read them
drop policy if exists strat_notes_read on public.strat_notes;
create policy strat_notes_read on public.strat_notes for select to authenticated
  using (public.is_staff() or public.is_member_of(team_id));
-- coaches, assistant coaches, analysts, the owner and admins write and remove them
drop policy if exists strat_notes_write on public.strat_notes;
create policy strat_notes_write on public.strat_notes for all to authenticated
  using (public.can_edit_scrims(team_id)) with check (public.can_edit_scrims(team_id));

notify pgrst, 'reload schema';
