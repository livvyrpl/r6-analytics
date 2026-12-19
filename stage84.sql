-- Stage 84: room for more than one extra source link on a game (Liquipedia and Challengermode on the same game, for example).
-- Safe to run twice. Changes no existing data.
alter table public.scout_matches add column if not exists more_links text[] not null default '{}';
