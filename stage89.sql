-- Liv Analytics, stage 89: "Games from" on scouted teams.
-- Paste this whole file into Supabase > SQL Editor > Run. It is safe to run more than once.
-- Scouting > a team > Settings > Games from. Only games, vetoes, rounds and scrims from that day on count for that team
-- (its page, Stats, Coach Deck, prep and pulls). Nothing is deleted: older games stay saved and still count for the other team in them.
alter table public.scout_teams add column if not exists games_from date;
