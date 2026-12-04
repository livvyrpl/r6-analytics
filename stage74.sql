-- Liv Analytics, stage 74: faster look-up of a player's rounds by name.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once. Nothing is removed.
--
-- Player stats now also count a player's games for their earlier teams (for example a player who came over
-- from another team), found by their roster name in every game library you can see. This index makes that
-- name search quick. The site works without it, only slower.
create index if not exists player_round_stats_key_pattern on public.player_round_stats (player_key text_pattern_ops);

notify pgrst, 'reload schema';
