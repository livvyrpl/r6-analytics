-- Liv Analytics, stage 79: player names on a game's rounds (Match Library > a game > Edit > Rounds).
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- Each game keeps the player in each of the 5 columns, for both teams, so the rounds show who played which operator.
-- Team 1 is the game's first team, team 2 its opponent. Nothing else changes.

alter table public.scout_matches
  add column if not exists t1_players text[] not null default '{}',
  add column if not exists t2_players text[] not null default '{}';

notify pgrst, 'reload schema';
