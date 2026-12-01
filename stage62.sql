-- Liv Analytics, stage 62: roster names linked to a former player can be changed again.
-- Paste this whole file into Supabase > SQL Editor > Run.
-- Run stage9.sql (roster) first. This file is safe to run more than once.

-- Before, every change to a roster name checked that its linked account is still a player on the team,
-- so a name linked to someone who left (shown as "Former player") could not be changed at all, not even
-- to mark it as an ex-player. Now the check only happens when the link itself changes.

-- coaches, assistant coaches, the owner and admins can change the roster
drop policy if exists team_roster_write on public.team_roster;
create policy team_roster_write on public.team_roster for all to authenticated
  using (public.can_edit_schedule(team_id))
  with check (public.can_edit_schedule(team_id));

-- a name can only be newly linked to an account that is a player on this team
create or replace function public.roster_link_check() returns trigger language plpgsql set search_path = public as $$
begin
  if new.linked_user_id is not null
     and (tg_op = 'INSERT' or new.linked_user_id is distinct from old.linked_user_id)
     and not public.goal_target_is_player(new.team_id, new.linked_user_id) then
    raise exception 'That account is not a player on this team';
  end if;
  return new;
end $$;
drop trigger if exists roster_link_check on public.team_roster;
create trigger roster_link_check before insert or update on public.team_roster
  for each row execute function public.roster_link_check();

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
