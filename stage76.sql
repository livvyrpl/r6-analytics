-- Liv Analytics, stage 76: saved round playlists for Team Intel's Round finder.
-- Paste this whole file into Supabase > SQL Editor > Run. Safe to run more than once.
--
-- A playlist is a named list of rounds (from the Round finder). Everyone on the team can see, save and delete them.

create table if not exists public.round_playlists (
  id uuid primary key default gen_random_uuid(),
  owner_team_id uuid not null references public.teams(id) on delete cascade,
  name text not null check (char_length(btrim(name)) between 1 and 80),
  team_label text not null default '',
  round_ids uuid[] not null default '{}',
  created_by uuid references public.profiles(id) on delete set null,
  created_at timestamptz not null default now()
);
create index if not exists round_playlists_owner on public.round_playlists (owner_team_id, created_at desc);

alter table public.round_playlists enable row level security;
drop policy if exists round_playlists_read on public.round_playlists;
create policy round_playlists_read on public.round_playlists for select to authenticated using (public.is_staff() or owner_team_id = any ((select public.my_member_teams())::uuid[]));
drop policy if exists round_playlists_write on public.round_playlists;
create policy round_playlists_write on public.round_playlists for all to authenticated
  using (public.is_staff() or owner_team_id = any ((select public.my_member_teams())::uuid[]))
  with check (public.is_staff() or owner_team_id = any ((select public.my_member_teams())::uuid[]));
grant select, insert, update, delete on public.round_playlists to authenticated;

-- tell Supabase to pick up the change straight away
notify pgrst, 'reload schema';
