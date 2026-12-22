-- Liv Analytics, stage 89: "Data from" on scouted teams.
-- Paste this whole file into Supabase > SQL Editor > Run. It is safe to run more than once.
-- Scouting > a team > Settings > Data from. Only data from that day on counts for that team, everywhere (games, rounds, vetoes,
-- scrims, player numbers, its page, Stats, Coach Deck, prep, Team Intel and pulls). Nothing is deleted: older data stays saved and still counts for the other team.
alter table public.scout_teams add column if not exists games_from date;
