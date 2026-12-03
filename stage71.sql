-- Liv Analytics, stage 71: everyone on a team can see the whole team's stats.
-- Paste this whole file into Supabase > SQL Editor > Run. Run stage70.sql first. Safe to run more than once.
--
-- Until now a player could only read their own rows of the replay numbers (KOST, K/D, openings, trades, plants, defuses).
-- Now every player on a team can read that team's rows. Only coaches, assistant coaches and analysts can change them, as before.

drop policy if exists player_round_stats_read on public.player_round_stats;
create policy player_round_stats_read on public.player_round_stats for select to authenticated
  using ((owner_team_id = any ((select public.my_see_teams())::uuid[]))
    or (owner_team_id = any ((select public.my_member_teams())::uuid[])));

notify pgrst, 'reload schema';
