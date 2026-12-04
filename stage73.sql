-- Liv Analytics, stage 73: what happened in each game round, and opponent tiers.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run all the earlier stage files first. This file is safe to run more than once. Nothing is removed.

-- worked out from the replay: who got the opening kill and when, if it was traded, plant, defuse, how long the round took,
-- and each side's biggest player advantage. Empty until pulled: new imports fill it in, and
-- "Pull round data" on the Stats page does the games already on the site. Scrims do not use it.
alter table public.scout_rounds add column if not exists facts jsonb;

-- an opponent's tier, set on their Scouting page (empty = worked out from their league)
alter table public.scout_teams add column if not exists tier text not null default '';

notify pgrst, 'reload schema';
