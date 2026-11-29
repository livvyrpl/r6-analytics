-- STAGE 54: players tick their scrim notes as seen. Safe to run more than once.
-- A player can only mark their own notes. When a coach changes a note, it counts as not seen again.

alter table public.scrim_player_notes add column if not exists seen_at timestamptz;

create or replace function public.scrim_note_seen(p_scrim uuid, p_seen boolean) returns timestamptz
language plpgsql security definer set search_path = public as $$
declare v timestamptz;
begin
  update scrim_player_notes set seen_at = case when p_seen then now() else null end
   where scrim_id = p_scrim and user_id = auth.uid()
   returning seen_at into v;
  if not found then raise exception 'That note is not yours.'; end if;
  return v;
end $$;
revoke all on function public.scrim_note_seen(uuid, boolean) from public, anon;
grant execute on function public.scrim_note_seen(uuid, boolean) to authenticated;

-- a changed note is new to the player again
create or replace function public.scrim_note_unseen() returns trigger language plpgsql as $$
begin
  if new.notes is distinct from old.notes then new.seen_at := null; end if;
  return new;
end $$;
drop trigger if exists scrim_note_unseen on public.scrim_player_notes;
create trigger scrim_note_unseen before update on public.scrim_player_notes
  for each row execute function public.scrim_note_unseen();

notify pgrst, 'reload schema';
