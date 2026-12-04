-- Liv Analytics, stage 75: speed (fixes "canceling statement due to statement timeout").
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once. Nothing is removed.
--
-- Stage 55 let every player on a team see its Anti-Strat and Drone Prep. Its rule asked "may this person see this
-- row?" again for every single row, looking up the person's teams each time. Stage 33 had made that once per request;
-- stage 55 put the slow way back on the scouting tables. With tens of thousands of replay rounds, the database now
-- runs out of time reading them. This works the person's teams out once per request again, with exactly the same
-- rules as stage 55: the owner and admins, teams that see every team (Cloud9), and members of the team.

create or replace function public.my_prep_teams() returns uuid[] language sql security definer stable set search_path = public as
$$ select case when public.is_staff() or public.sees_all_teams() then coalesce((select array_agg(id) from teams), '{}')
   else coalesce((select array_agg(tm.team_id) from team_members tm join profiles p on p.id = tm.user_id
     where tm.user_id = auth.uid() and not p.suspended), '{}') end $$;
revoke all on function public.my_prep_teams() from public, anon;
grant execute on function public.my_prep_teams() to authenticated;

-- what Anti-Strat, Drone Prep and the scouting pages read
do $$ declare t text; begin
  foreach t in array array['scout_teams','scout_matches','scout_vetoes','scout_rounds','scout_scoreboard','scout_events','prep_logs'] loop
    continue when to_regclass('public.' || t) is null;
    execute format('drop policy if exists %I on public.%I', t || '_read', t);
    execute format('create policy %I on public.%I for select to authenticated using (owner_team_id = any ((select public.my_prep_teams())::uuid[]))', t || '_read', t);
  end loop;
end $$;

-- the scoreboard's change rule was also checked row by row (and runs on every read too); same people as before
drop policy if exists scout_scoreboard_write on public.scout_scoreboard;
create policy scout_scoreboard_write on public.scout_scoreboard for all to authenticated
  using (owner_team_id = any ((select public.my_edit_teams())::uuid[]))
  with check (owner_team_id = any ((select public.my_edit_teams())::uuid[]));

-- scoreboards are read a team at a time in id order
create index if not exists scout_scoreboard_owner_id on public.scout_scoreboard (owner_team_id, id);
create index if not exists prep_logs_owner_id on public.prep_logs (owner_team_id, id);
analyze public.scout_rounds; analyze public.scout_matches; analyze public.scout_scoreboard;

notify pgrst, 'reload schema';
