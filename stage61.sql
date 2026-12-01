-- Liv Analytics, stage 61: deaths and trades on scrim rounds.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage60.sql first. This file is safe to run more than once.

-- for each of our players in a round: did they die, was the death traded, and by which teammate
-- (kept as {"0": {"t": 1, "by": "Atom"}, "2": {"t": 0}}, the key being the player's column)
alter table public.scrim_rounds add column if not exists deaths jsonb not null default '{}'::jsonb;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
