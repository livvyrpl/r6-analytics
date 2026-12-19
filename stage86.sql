-- Liv Analytics, stage 86: replays for scrims.
-- Paste this whole file into Supabase > SQL Editor > Run. Run stages 60, 61, 64, 68, 69 and 81 first. Safe to run more than once.
--
-- A scrim map remembers which replay it was filled in from, so the same replay is recognised next time.
alter table public.scrim_map_results add column if not exists replay_match_id text not null default '';
create index if not exists scrim_map_results_replay on public.scrim_map_results (team_id, replay_match_id) where replay_match_id <> '';

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
