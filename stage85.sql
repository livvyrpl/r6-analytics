-- Liv Analytics, stage 85: live round logging for games (not only scrims).
-- Paste this whole file into Supabase > SQL Editor > Run. Run stages 65, 68, 69, 73 and 79 first. Safe to run more than once.
--
-- Each game round can keep its live log (Kill, Death and Plant clicks), opening duels, deaths, trades, plant and defuse.
alter table public.scout_rounds add column if not exists live jsonb;

-- rounds logged live have no headshots: empty instead of 0, so they don't pull down anyone's headshot %
alter table public.player_round_stats alter column headshots drop not null;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
