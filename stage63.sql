-- Liv Analytics, stage 63: roster numbers, so the roster keeps the order you set.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage9.sql (roster) first. This file is safe to run more than once.

-- the number set in Team Settings (1 = first); names without a number come after, by name.
-- Scrim rounds fill our five columns from players 1 to 5.
alter table public.team_roster add column if not exists sort_order smallint check (sort_order is null or sort_order between 1 and 99);

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
