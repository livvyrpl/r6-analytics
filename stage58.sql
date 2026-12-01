-- STAGE 58: scrim player notes go by roster name and map. Safe to run more than once.
-- A note is now: one roster player (from team settings, with or without an account), one map (or the whole scrim) and the
-- text. A player with an account linked to that roster name still sees it in their Player Hub and ticks it as seen.

alter table public.scrim_player_notes add column if not exists id uuid default gen_random_uuid();
update public.scrim_player_notes set id = gen_random_uuid() where id is null;
alter table public.scrim_player_notes alter column id set not null;
alter table public.scrim_player_notes add column if not exists roster_id uuid references public.team_roster(id) on delete cascade;
alter table public.scrim_player_notes add column if not exists map text not null default '';
alter table public.scrim_player_notes add column if not exists created_at timestamptz not null default now();

-- the key was one note per player per scrim; now each note has its own id
do $$ begin
  if exists (select 1 from pg_constraint where conrelid = 'public.scrim_player_notes'::regclass and contype = 'p'
             and pg_get_constraintdef(oid) like '%scrim_id, user_id%') then
    alter table public.scrim_player_notes drop constraint scrim_player_notes_pkey;
  end if;
  if not exists (select 1 from pg_constraint where conrelid = 'public.scrim_player_notes'::regclass and contype = 'p') then
    alter table public.scrim_player_notes add primary key (id);
  end if;
end $$;
alter table public.scrim_player_notes alter column user_id drop not null;
create index if not exists scrim_player_notes_scrim on public.scrim_player_notes (scrim_id);

-- older notes: tied to the roster name linked to that player's account (a roster name is added for players without one)
update public.scrim_player_notes n set roster_id = r.id
  from public.team_roster r where n.roster_id is null and r.team_id = n.team_id and r.linked_user_id = n.user_id;
insert into public.team_roster (team_id, name, linked_user_id)
  select distinct on (n.team_id, n.user_id) n.team_id, left(coalesce(nullif(btrim(p.display_name), ''), 'Player'), 60), n.user_id
  from public.scrim_player_notes n join public.profiles p on p.id = n.user_id
  where n.roster_id is null
  on conflict (team_id, name_key) do nothing;
update public.scrim_player_notes n set roster_id = r.id
  from public.team_roster r where n.roster_id is null and r.team_id = n.team_id and r.linked_user_id = n.user_id;

-- when a roster name is linked to an account (or unlinked), its notes follow
create or replace function public.roster_link_follow() returns trigger language plpgsql security definer set search_path = public as $$
begin
  if new.linked_user_id is distinct from old.linked_user_id then
    update scrim_player_notes set user_id = new.linked_user_id where roster_id = new.id;
  end if;
  return new;
end $$;
drop trigger if exists roster_link_follow on public.team_roster;
create trigger roster_link_follow after update on public.team_roster for each row execute function public.roster_link_follow();

-- a player ticks one note as seen (their own: written to them or to the roster name linked to them)
create or replace function public.scrim_note_seen_id(p_id uuid, p_seen boolean) returns timestamptz
language plpgsql security definer set search_path = public as $$
declare v timestamptz;
begin
  update scrim_player_notes set seen_at = case when p_seen then now() else null end
   where id = p_id and (user_id = auth.uid() or roster_id in (select id from team_roster where linked_user_id = auth.uid()))
   returning seen_at into v;
  if not found then raise exception 'That note is not yours.'; end if;
  return v;
end $$;
revoke all on function public.scrim_note_seen_id(uuid, boolean) from public, anon;
grant execute on function public.scrim_note_seen_id(uuid, boolean) to authenticated;

notify pgrst, 'reload schema';
