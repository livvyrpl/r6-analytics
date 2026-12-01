-- Liv Analytics, stage 64: team opening kill and death on scrim rounds.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage60.sql first. This file is safe to run more than once.

-- Team OPK / OPD: our team's first kill and first death in the round (one of our players).
-- The columns already there (opening_kill, opening_death) are the Game OPK / OPD: the round's first kill and death,
-- one of our players or the other team.
alter table public.scrim_rounds
  add column if not exists team_opening_kill text not null default '' check (char_length(team_opening_kill) <= 60),
  add column if not exists team_opening_death text not null default '' check (char_length(team_opening_death) <= 60);

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
