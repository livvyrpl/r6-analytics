-- Liv Analytics, stage 65: openings and trades from game replays.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage12.sql (player stats) first. This file is safe to run more than once.

-- for each player in each replay round, worked out from the kill feed:
--   tok / tod   = their team's first kill / first death of the round was theirs
--   rok / rod   = the round's first kill / first death was theirs
--   traded      = they died and a teammate killed their killer within 10 seconds
--   trade_kills = how many of their kills traded a teammate
-- Empty (null) until worked out: new imports fill them in, and "Fill in from replays" on the Stats page does older ones.
alter table public.player_round_stats
  add column if not exists tok boolean,
  add column if not exists tod boolean,
  add column if not exists rok boolean,
  add column if not exists rod boolean,
  add column if not exists traded boolean,
  add column if not exists trade_kills smallint;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
