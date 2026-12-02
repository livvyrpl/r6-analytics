-- Liv Analytics, stage 66: other names for roster players.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage9.sql (roster) first. This file is safe to run more than once.

-- other in-game names a player has used (old names, tags, spellings); replays and stats under any of them count as this player
alter table public.team_roster add column if not exists aliases text[] not null default '{}';

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
