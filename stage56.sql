-- STAGE 56: mark parts of a series as "no data" (not available anywhere), so they stop counting as missing. Safe to run more than once.
-- Keys: maps (score), bans, board (scoreboard), log (round log), ops (operators), vod, veto, src (source).
alter table public.scout_matches add column if not exists no_data text[] not null default '{}';
notify pgrst, 'reload schema';
