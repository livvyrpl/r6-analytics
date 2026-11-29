-- Events: teams added or taken off by hand on an event from Liquipedia, so "Update teams" keeps those changes.
-- Safe to run more than once.

alter table public.scout_events add column if not exists extra_teams text[] not null default '{}';
alter table public.scout_events add column if not exists removed_teams text[] not null default '{}';
