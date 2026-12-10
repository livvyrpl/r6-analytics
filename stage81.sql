-- Liv Analytics, stage 81: live round logging for scrims.
-- Paste this whole file into Supabase > SQL Editor > Run. Run stage60.sql (scrim rounds) first. Safe to run more than once.
--
-- Each scrim round keeps the Kill and Death clicks made while it was played (who, kill or death, and the time on the
-- round clock), so the log can be shown and fixed later. Openings, deaths, trades and the scoreboard are worked out from it.
alter table public.scrim_rounds add column if not exists live_log jsonb not null default '[]'::jsonb;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
