-- Cloud 9 is an exception: its members see every team on the site (other coaches see only their own team),
-- so for example the Events team picker can offer all teams. Safe to run more than once.

alter table public.teams add column if not exists sees_all_teams boolean not null default false;

update public.teams set sees_all_teams = true
 where regexp_replace(lower(name), '[^a-z0-9]', '', 'g') = 'cloud9';

-- true for staff, and for members of a team allowed to see all teams
create or replace function public.sees_all_teams() returns boolean language sql security definer stable set search_path = public as
$$ select public.is_staff() or exists(
     select 1 from team_members tm join teams t on t.id = tm.team_id join profiles p on p.id = tm.user_id
      where tm.user_id = auth.uid() and t.sees_all_teams and not p.suspended) $$;

drop policy if exists teams_read on public.teams;
create policy teams_read on public.teams for select to authenticated
  using (public.is_staff() or public.is_member_of(id) or public.sees_all_teams());
