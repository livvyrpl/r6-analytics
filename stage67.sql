-- Liv Analytics, stage 67: every team member can be on the roster, staff too.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage9.sql (roster) first. This file is safe to run more than once.

-- Everyone on a team (in Manage Users) now gets a roster name, so a roster name can be linked to any member of
-- the team, not only to players. Linking to someone outside the team is still refused.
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

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
