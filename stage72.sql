-- Liv Analytics, stage 72: scrim rounds follow the same rules as scrims.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run all the earlier stage files first. This file is safe to run more than once.
-- Everyone on the team who can see its scrims can see the rounds too (Scrim stats, Include scrims),
-- and everyone who can edit its scrims, captains included, can edit the rounds.
drop policy if exists scrim_rounds_read on public.scrim_rounds;
create policy scrim_rounds_read on public.scrim_rounds for select to authenticated
  using (team_id = any ((select public.my_scrim_see_teams())::uuid[]));
drop policy if exists scrim_rounds_write on public.scrim_rounds;
create policy scrim_rounds_write on public.scrim_rounds for all to authenticated
  using (team_id = any ((select public.my_scrim_edit_teams())::uuid[]))
  with check (team_id = any ((select public.my_scrim_edit_teams())::uuid[]));

notify pgrst, 'reload schema';
