-- STAGE 53: the Captain role, and Scrims for everyone on the team. Safe to run more than once.
--  * Captain is a new team role. A captain counts as a player (own goals, journal, stats, off days),
--    can read every player's goals, journal and stats (like a coach, but cannot set goals for others),
--    and can add and change scrims.
--  * Everyone on a team can now see its scrims. Coaches, assistant coaches, analysts and captains can add and change them.

-- the new role is allowed
do $$ declare c record; begin
  for c in select conname from pg_constraint where conrelid = 'public.team_members'::regclass and contype = 'c' and pg_get_constraintdef(oid) ~ 'roles' loop
    execute format('alter table public.team_members drop constraint %I', c.conname);
  end loop;
end $$;
alter table public.team_members add constraint team_members_roles_check
  check (roles <@ array['coach','assistant_coach','analyst','captain','player']);

-- a captain keeps their own journal and goals, can be given goals, and marks their own off days
create or replace function public.has_player_role(t uuid) returns boolean language sql security definer stable set search_path = public as
$$ select exists(select 1 from team_members tm join profiles p on p.id = tm.user_id
   where tm.team_id = t and tm.user_id = auth.uid() and not p.suspended and tm.roles && array['player','captain']) $$;
create or replace function public.goal_target_is_player(t uuid, u uuid) returns boolean language sql security definer stable set search_path = public as
$$ select exists(select 1 from team_members tm join profiles p on p.id = tm.user_id
   where tm.team_id = t and tm.user_id = u and not p.suspended and tm.roles && array['player','captain']) $$;
create or replace function public.can_mark_own_off_day(t uuid) returns boolean language sql security definer stable set search_path = public as
$$ select exists(select 1 from team_members tm join profiles p on p.id = tm.user_id
   where tm.team_id = t and tm.user_id = auth.uid() and not p.suspended and tm.roles && array['player','analyst','captain']) $$;

-- a captain reads every player's goals, journal and stats, like coaches (read only)
create or replace function public.can_read_player_data(t uuid) returns boolean language sql security definer stable set search_path = public as
$$ select public.is_staff() or exists(select 1 from team_members tm join profiles p on p.id = tm.user_id
   where tm.team_id = t and tm.user_id = auth.uid() and not p.suspended
   and tm.roles && array['coach','assistant_coach','captain']) $$;

-- player stats from replays: also readable by whoever can read player data (captains)
drop policy if exists player_round_stats_read on public.player_round_stats;
create policy player_round_stats_read on public.player_round_stats for select to authenticated
  using ((owner_team_id = any ((select public.my_see_teams())::uuid[]))
    or public.can_read_player_data(owner_team_id)
    or ((owner_team_id = any ((select public.my_member_teams())::uuid[])) and (user_id = auth.uid() or exists (
      select 1 from public.team_roster r
      where r.team_id = player_round_stats.owner_team_id
        and r.name_key = player_round_stats.player_key
        and r.linked_user_id = auth.uid()))));

-- SCRIMS: who sees them (everyone on the team) and who changes them, worked out once per request
create or replace function public.my_scrim_see_teams() returns uuid[] language sql security definer stable set search_path = public as
$$ select case when public.is_staff() then coalesce((select array_agg(id) from teams), '{}')
   else coalesce((select array_agg(tm.team_id) from team_members tm join profiles p on p.id = tm.user_id
     where tm.user_id = auth.uid() and not p.suspended), '{}') end $$;
create or replace function public.my_scrim_edit_teams() returns uuid[] language sql security definer stable set search_path = public as
$$ select case when public.is_staff() then coalesce((select array_agg(id) from teams), '{}')
   else coalesce((select array_agg(tm.team_id) from team_members tm join profiles p on p.id = tm.user_id
     where tm.user_id = auth.uid() and not p.suspended and tm.roles && array['coach','assistant_coach','analyst','captain']), '{}') end $$;
grant execute on function public.my_scrim_see_teams() to authenticated;
grant execute on function public.my_scrim_edit_teams() to authenticated;
do $$ declare t text; begin
  foreach t in array array['scrims','scrim_player_notes','scrim_map_results','scrim_vod_notes'] loop
    execute format('drop policy if exists %I on public.%I', case t when 'scrims' then 'scrims_read' when 'scrim_player_notes' then 'scrim_notes_read' else t || '_read' end, t);
    execute format('drop policy if exists %I on public.%I', case t when 'scrims' then 'scrims_write' when 'scrim_player_notes' then 'scrim_notes_write' else t || '_write' end, t);
    execute format('create policy %I on public.%I for select to authenticated using (team_id = any ((select public.my_scrim_see_teams())::uuid[]))',
      case t when 'scrims' then 'scrims_read' when 'scrim_player_notes' then 'scrim_notes_read' else t || '_read' end, t);
    execute format('create policy %I on public.%I for all to authenticated using (team_id = any ((select public.my_scrim_edit_teams())::uuid[])) with check (team_id = any ((select public.my_scrim_edit_teams())::uuid[]))',
      case t when 'scrims' then 'scrims_write' when 'scrim_player_notes' then 'scrim_notes_write' else t || '_write' end, t);
  end loop;
end $$;

notify pgrst, 'reload schema';
