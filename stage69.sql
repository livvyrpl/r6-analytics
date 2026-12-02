-- Liv Analytics, stage 69: defuses on scrim rounds and in player stats.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage68.sql first. This file is safe to run more than once.

-- scrim rounds: was the planted bomb defused, and by which of our players when we defended
alter table public.scrim_rounds
  add column if not exists defused boolean not null default false,
  add column if not exists defused_by text not null default '' check (char_length(defused_by) <= 60);

-- game replays: did this player defuse in the round (1 or 0). Empty (null) until worked out: new imports fill it in,
-- and "Fill in from older replays" on the Stats page does older ones.
alter table public.player_round_stats
  add column if not exists defuses smallint;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
