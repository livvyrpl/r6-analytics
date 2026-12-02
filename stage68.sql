-- Liv Analytics, stage 68: bomb plants on scrim rounds and in player stats.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage60.sql and stage65.sql first. This file is safe to run more than once.

-- scrim rounds: was the bomb planted ('yes', 'no', or blank when not filled in), and by which of our players when we attacked
alter table public.scrim_rounds
  add column if not exists plant text not null default '' check (plant in ('', 'yes', 'no')),
  add column if not exists planted_by text not null default '' check (char_length(planted_by) <= 60);

-- game replays: did this player plant in the round (1 or 0). Empty (null) until worked out: new imports fill it in,
-- and "Fill in from older replays" on the Stats page does older ones.
alter table public.player_round_stats
  add column if not exists plants smallint;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
