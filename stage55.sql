-- STAGE 55: every player on a team can see its Anti-Strat and Drone Prep (read only). Safe to run more than once.
-- Changing them stays with coaches, assistant coaches and analysts. Cloud9 keeps seeing every team.

create or replace function public.can_see_prep(t uuid) returns boolean
language sql security definer stable set search_path = public as
$$ select public.is_staff() or public.sees_all_teams() or exists(
     select 1 from team_members tm join profiles p on p.id = tm.user_id
      where tm.team_id = t and tm.user_id = auth.uid() and not p.suspended) $$;
revoke all on function public.can_see_prep(uuid) from public, anon;
grant execute on function public.can_see_prep(uuid) to authenticated;

-- what Anti-Strat and Drone Prep read: the scouted teams, matches, vetoes, rounds, scoreboards, events and prep notes
do $$ declare t text; begin
  foreach t in array array['scout_teams','scout_matches','scout_vetoes','scout_rounds','scout_scoreboard','scout_events','prep_logs'] loop
    continue when to_regclass('public.' || t) is null;
    execute format('drop policy if exists %I on public.%I', t || '_read', t);
    execute format('create policy %I on public.%I for select to authenticated using (public.can_see_prep(owner_team_id))', t || '_read', t);
  end loop;
end $$;

-- the 2D replays
drop policy if exists replays_read on storage.objects;
create policy replays_read on storage.objects for select to authenticated
  using (bucket_id = 'replays' and public.can_see_prep(((storage.foldername(name))[1])::uuid));

notify pgrst, 'reload schema';
