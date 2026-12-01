-- STAGE 59: players go by the roster in team settings. Safe to run more than once. Run stage58.sql first.
-- A coach adds a player's name to the roster and can give them goals, off days and scrim notes straight away, with no
-- account. Adding an email to that roster name gives them access: an account with that email is linked now, otherwise
-- an invite is made and the name is linked when they sign up. Goals, off days and notes follow the account once linked.

-- goals and off days: tied to a roster name
alter table public.journal_goals add column if not exists roster_id uuid references public.team_roster(id) on delete cascade;
alter table public.journal_goals alter column user_id drop not null;
alter table public.journal_notes alter column user_id drop not null;
alter table public.schedule_entries add column if not exists roster_id uuid references public.team_roster(id) on delete cascade;
update public.journal_goals g set roster_id = r.id from public.team_roster r
  where g.roster_id is null and r.team_id = g.team_id and r.linked_user_id = g.user_id;
update public.schedule_entries e set roster_id = r.id from public.team_roster r
  where e.roster_id is null and e.user_id is not null and r.team_id = e.team_id and r.linked_user_id = e.user_id;

-- a goal set by a coach for a roster name (with or without an account)
create or replace function public.guard_journal_goal() returns trigger language plpgsql set search_path = public as $$
begin
  if tg_op = 'INSERT' then
    new.assigned_by := case when new.user_id is not null and auth.uid() = new.user_id then null else auth.uid() end;
    return new;
  end if;
  new.assigned_by := old.assigned_by;
  if auth.uid() is not null then
    if new.team_id <> old.team_id or (old.user_id is not null and new.user_id is distinct from old.user_id and auth.uid() = old.user_id) then
      raise exception 'A goal cannot be moved to another player or team';
    end if;
    if old.assigned_by is not null and auth.uid() = old.user_id
      and (new.title <> old.title or new.description <> old.description or new.deadline is distinct from old.deadline) then
      raise exception 'This goal was set by a coach. You can update its status and add progress notes.';
    end if;
  end if;
  return new;
end $$;
drop policy if exists journal_goals_coach_add on public.journal_goals;
create policy journal_goals_coach_add on public.journal_goals for insert to authenticated
  with check (public.can_edit_schedule(team_id)
    and (user_id is null or (user_id <> auth.uid() and public.goal_target_is_player(team_id, user_id)))
    and (roster_id is null or exists (select 1 from public.team_roster r where r.id = roster_id and r.team_id = journal_goals.team_id))
    and (user_id is not null or roster_id is not null));

-- when a roster name is linked to an account (or unlinked), everything written to it follows
create or replace function public.roster_link_follow() returns trigger language plpgsql security definer set search_path = public as $$
begin
  if new.linked_user_id is distinct from old.linked_user_id then
    update scrim_player_notes set user_id = new.linked_user_id where roster_id = new.id;
    update journal_goals set user_id = new.linked_user_id where roster_id = new.id;
    update schedule_entries set user_id = new.linked_user_id where roster_id = new.id;
  end if;
  return new;
end $$;
drop trigger if exists roster_link_follow on public.team_roster;
create trigger roster_link_follow after update on public.team_roster for each row execute function public.roster_link_follow();

-- giving a roster name access by email (coaches, assistant coaches, the owner and admins). The email is only kept on the
-- invite until they sign up; it is never shown on the site.
create or replace function public.roster_give_access(p_roster uuid, p_email text) returns text
language plpgsql security definer set search_path = public as $$
declare r team_roster; e text := lower(btrim(coalesce(p_email, ''))); u uuid; el jsonb;
begin
  select * into r from team_roster where id = p_roster;
  if not found then raise exception 'That roster name no longer exists.'; end if;
  if not public.can_edit_schedule(r.team_id) then raise exception 'Only coaches can give players access.'; end if;
  if e !~ '^[^@\s]+@[^@\s]+\.[^@\s]+$' then raise exception 'That does not look like an email address.'; end if;
  select id into u from profiles where lower(email) = e;
  if u is not null then
    insert into team_members (team_id, user_id, roles) values (r.team_id, u, array['player'])
      on conflict (team_id, user_id) do update set roles = case when 'player' = any(team_members.roles) then team_members.roles else array_append(team_members.roles, 'player') end;
    update team_roster set linked_user_id = null where team_id = r.team_id and linked_user_id = u and id <> r.id;
    update team_roster set linked_user_id = u where id = r.id;
    return 'linked';
  end if;
  el := jsonb_build_object('team_id', r.team_id, 'roles', jsonb_build_array('player'), 'roster_id', r.id);
  insert into invites (email, site_role, assignments) values (e, 'member', jsonb_build_array(el))
    on conflict (email) do update set assignments =
      (select coalesce(jsonb_agg(x), '[]'::jsonb) from jsonb_array_elements(invites.assignments) x where x->>'team_id' <> r.team_id::text) || jsonb_build_array(el);
  return 'invited';
end $$;
revoke all on function public.roster_give_access(uuid, text) from public, anon;
grant execute on function public.roster_give_access(uuid, text) to authenticated;

-- which roster names are waiting on an invite (no emails, just the names' ids)
create or replace function public.roster_invited(p_team uuid) returns uuid[]
language sql security definer stable set search_path = public as $$
  select case when public.can_edit_schedule(p_team) then coalesce(array_agg((x->>'roster_id')::uuid), '{}') else '{}' end
  from invites, jsonb_array_elements(assignments) x where x->>'team_id' = p_team::text and x ? 'roster_id' $$;
revoke all on function public.roster_invited(uuid) from public, anon;
grant execute on function public.roster_invited(uuid) to authenticated;

-- sign-up: an invite made from a roster name links that name to the new account
create or replace function public.handle_new_user() returns trigger language plpgsql security definer set search_path = public as $$
declare inv invites; a jsonb;
begin
  if not exists (select 1 from profiles where site_role = 'owner') then
    insert into profiles (id, email, site_role) values (new.id, new.email, 'owner');
    return new;
  end if;
  select * into inv from invites where email = lower(new.email);
  if not found then
    if coalesce((select open_signups from site_settings where id), false) then
      insert into profiles (id, email, site_role) values (new.id, new.email, 'member');
      return new;
    end if;
    raise exception 'This email has not been invited';
  end if;
  insert into profiles (id, email, site_role) values (new.id, new.email, inv.site_role);
  for a in select * from jsonb_array_elements(inv.assignments) loop
    insert into team_members (team_id, user_id, roles)
    values ((a->>'team_id')::uuid, new.id, array(select jsonb_array_elements_text(a->'roles')))
    on conflict (team_id, user_id) do update set roles = excluded.roles;
    if a ? 'roster_id' then
      update team_roster set linked_user_id = new.id where id = (a->>'roster_id')::uuid and linked_user_id is null;
    end if;
  end loop;
  delete from invites where email = inv.email;
  return new;
end $$;

notify pgrst, 'reload schema';
