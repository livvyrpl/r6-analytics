-- Liv Analytics, stage 80: names you give people, and who can see emails.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- 1. Emails are only readable by the owner and by the coaches (coach or assistant coach) of a team the person is on.
--    Everyone else, admins included, can still see names, roles and teams, but not emails.
-- 2. The owner, admins and a person's coaches can set the name shown for that person (Admin > Manage users).
-- 3. When someone signs up from a roster invite, their account takes that roster name.

-- 1. emails: hidden from normal reads
revoke select on public.profiles from authenticated;
grant select (id, display_name, site_role, suspended, created_at) on public.profiles to authenticated;

create or replace function public.coaches_user(u uuid) returns boolean
language sql security definer stable set search_path = public as $$
  select exists(select 1 from team_members a join team_members b on a.team_id = b.team_id join profiles p on p.id = a.user_id
    where a.user_id = auth.uid() and b.user_id = u and not p.suspended
      and a.roles && array['coach','assistant_coach']) $$;
revoke all on function public.coaches_user(uuid) from public, anon;
grant execute on function public.coaches_user(uuid) to authenticated;

create or replace function public.user_emails(p_ids uuid[]) returns table(id uuid, email text)
language sql security definer stable set search_path = public as $$
  select p.id, p.email from profiles p
  where p.id = any(p_ids) and (public.is_owner() or p.id = auth.uid() or public.coaches_user(p.id)) $$;
revoke all on function public.user_emails(uuid[]) from public, anon;
grant execute on function public.user_emails(uuid[]) to authenticated;

-- for Create team and invites: does this email already have an account? (owner and admins; gives back only the id)
create or replace function public.user_id_by_email(p_email text) returns uuid
language sql security definer stable set search_path = public as $$
  select case when public.is_staff() then (select id from profiles where lower(email) = lower(btrim(p_email)) limit 1) end $$;
revoke all on function public.user_id_by_email(text) from public, anon;
grant execute on function public.user_id_by_email(text) to authenticated;

-- 2. names
create or replace function public.set_user_name(p_user uuid, p_name text) returns void
language plpgsql security definer set search_path = public as $$
begin
  if not (public.is_staff() or p_user = auth.uid() or public.coaches_user(p_user)) then
    raise exception 'Only the owner, admins and their coaches can change this name.';
  end if;
  update profiles set display_name = nullif(left(btrim(coalesce(p_name, '')), 60), '') where id = p_user;
  -- a placeholder roster name ("Team member") made for them takes the new name, where that name is free
  if nullif(btrim(coalesce(p_name, '')), '') is not null then
    update team_roster r set name = left(btrim(p_name), 60)
    where r.linked_user_id = p_user and r.name ~* '^team member( [0-9]+)?$'
      and not exists(select 1 from team_roster x where x.team_id = r.team_id and x.id <> r.id and x.name_key = lower(btrim(left(p_name, 60))));
  end if;
end $$;
revoke all on function public.set_user_name(uuid, text) from public, anon;
grant execute on function public.set_user_name(uuid, text) to authenticated;

-- (from stage67) every team member can be on the roster, staff too; linking someone outside the team is still refused
drop policy if exists team_roster_write on public.team_roster;
create policy team_roster_write on public.team_roster for all to authenticated
  using (public.can_edit_schedule(team_id))
  with check (public.can_edit_schedule(team_id));
create or replace function public.roster_link_check() returns trigger language plpgsql set search_path = public as $$
begin
  if new.linked_user_id is not null
     and (tg_op = 'INSERT' or new.linked_user_id is distinct from old.linked_user_id)
     and not exists (select 1 from team_members tm where tm.team_id = new.team_id and tm.user_id = new.linked_user_id) then
    raise exception 'That account is not on this team';
  end if;
  return new;
end $$;
drop trigger if exists roster_link_check on public.team_roster;
create trigger roster_link_check before insert or update on public.team_roster
  for each row execute function public.roster_link_check();

-- 4. anyone given a role on a team is put on that team's roster (linked to their account): players as Player,
--    everyone else as Staff. A roster name with their name and no account is linked instead of adding a new one.
create or replace function public.auto_roster(p_team uuid, p_user uuid, p_roles text[]) returns void
language plpgsql security definer set search_path = public as $$
declare base text; nm text; i int := 1; rid uuid;
begin
  if exists(select 1 from team_roster where team_id = p_team and linked_user_id = p_user) then return; end if;
  select nullif(btrim(display_name), '') into base from profiles where id = p_user;
  if base is not null then
    select id into rid from team_roster where team_id = p_team and linked_user_id is null and name_key = lower(btrim(left(base, 60))) limit 1;
    if rid is not null then update team_roster set linked_user_id = p_user where id = rid; return; end if;
  end if;
  base := left(coalesce(base, 'Team member'), 55); nm := base;
  while exists(select 1 from team_roster where team_id = p_team and name_key = lower(btrim(nm))) loop
    i := i + 1; nm := base || ' ' || i;
  end loop;
  insert into team_roster (team_id, name, linked_user_id, kind)
  values (p_team, nm, p_user, case when 'player' = any(p_roles) then 'player' else 'staff' end);
end $$;
revoke all on function public.auto_roster(uuid, uuid, text[]) from public, anon, authenticated;

create or replace function public.tm_auto_roster() returns trigger language plpgsql security definer set search_path = public as $$
begin
  -- a roster invite names the roster row itself, so nothing is added then
  if coalesce(current_setting('liv.no_auto_roster', true), '') = '1' then return new; end if;
  perform public.auto_roster(new.team_id, new.user_id, new.roles);
  return new;
end $$;
revoke all on function public.tm_auto_roster() from public, anon, authenticated;
drop trigger if exists tm_auto_roster on public.team_members;
create trigger tm_auto_roster after insert on public.team_members for each row execute function public.tm_auto_roster();

-- everyone already on a team but not on its roster yet
do $$ declare m record; begin
  for m in select tm.* from team_members tm where not exists
    (select 1 from team_roster r where r.team_id = tm.team_id and r.linked_user_id = tm.user_id) loop
    perform public.auto_roster(m.team_id, m.user_id, m.roles);
  end loop;
end $$;

-- giving a roster name access to someone who already has an account links that name (no extra roster row)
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
    perform set_config('liv.no_auto_roster', '1', true);
    insert into team_members (team_id, user_id, roles) values (r.team_id, u, array['player'])
      on conflict (team_id, user_id) do update set roles = case when 'player' = any(team_members.roles) then team_members.roles else array_append(team_members.roles, 'player') end;
    perform set_config('liv.no_auto_roster', '', true);
    -- a placeholder row made for them earlier goes; any other roster name they had is just unlinked
    delete from team_roster where team_id = r.team_id and linked_user_id = u and id <> r.id and name ~* '^team member( [0-9]+)?$';
    update team_roster set linked_user_id = null where team_id = r.team_id and linked_user_id = u and id <> r.id;
    update team_roster set linked_user_id = u where id = r.id;
    update profiles set display_name = left(r.name, 60) where id = u and display_name is null;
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

-- 3. sign-up from a roster invite: link the roster name and use it as their name
create or replace function public.handle_new_user() returns trigger language plpgsql security definer set search_path = public as $$
declare inv invites; a jsonb; rn text;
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
    perform set_config('liv.no_auto_roster', case when a ? 'roster_id' and exists(select 1 from team_roster where id = (a->>'roster_id')::uuid and linked_user_id is null) then '1' else '' end, true);
    insert into team_members (team_id, user_id, roles)
    values ((a->>'team_id')::uuid, new.id, array(select jsonb_array_elements_text(a->'roles')))
    on conflict (team_id, user_id) do update set roles = excluded.roles;
    perform set_config('liv.no_auto_roster', '', true);
    if a ? 'roster_id' then
      update team_roster set linked_user_id = new.id where id = (a->>'roster_id')::uuid and linked_user_id is null returning name into rn;
      if rn is not null then update profiles set display_name = left(rn, 60) where id = new.id and display_name is null; end if;
    end if;
  end loop;
  delete from invites where email = inv.email;
  return new;
end $$;

notify pgrst, 'reload schema';
