-- Liv Analytics, stage 88: the owner links older data (saved before stage 87, so nobody is recorded for it) to themselves.
-- Paste this whole file into Supabase > SQL Editor > Run. Run stage87.sql first. It is safe to run more than once.
-- Manage users > the owner's own page > each team > "Link older data to me". Only the owner, only for themselves.

-- how much older data a team has, and who else the activity log says added games, vetoes or scrims there
create or replace function public.claim_preview(p_team uuid) returns jsonb language plpgsql security definer stable set search_path = public as $$
begin
  if not public.is_owner() then raise exception 'Only the owner can do this.'; end if;
  return jsonb_build_object(
    'games', (select count(*) from scout_matches where owner_team_id = p_team and entered_by is null),
    'rounds', (select count(*) from scout_rounds where owner_team_id = p_team and entered_by is null),
    'vetoes', (select count(*) from scout_vetoes where owner_team_id = p_team and entered_by is null),
    'scrims', (select count(*) from scrims where team_id = p_team and entered_by is null),
    'others', (select coalesce(jsonb_agg(jsonb_build_object('name', who, 'n', n) order by n desc), '[]') from (
      select coalesce(nullif(p.display_name, ''), nullif(l.user_email, ''), 'Someone') who, sum(l.n)::int n
        from activity_log l left join profiles p on p.id = l.user_id
       where l.team_id = p_team and l.action = 'added' and l.tbl in ('scout_matches', 'scout_vetoes', 'scrims', 'scrim_map_results')
         and l.user_id is not null and l.user_id <> auth.uid()
       group by 1) o));
end $$;
revoke all on function public.claim_preview(uuid) from public, anon;
grant execute on function public.claim_preview(uuid) to authenticated;

-- links every row of the team that has nobody recorded to the owner
create or replace function public.claim_old_data(p_team uuid) returns jsonb language plpgsql security definer set search_path = public as $$
declare me uuid := auth.uid(); g int; r int; v int; s int; k int;
begin
  if not public.is_owner() then raise exception 'Only the owner can do this.'; end if;
  update scout_matches set entered_by = me where owner_team_id = p_team and entered_by is null; get diagnostics g = row_count;
  update scout_rounds set entered_by = me where owner_team_id = p_team and entered_by is null; get diagnostics r = row_count;
  update scout_vetoes set entered_by = me where owner_team_id = p_team and entered_by is null; get diagnostics v = row_count;
  update scrims set entered_by = me where team_id = p_team and entered_by is null; get diagnostics s = row_count;
  update scout_scoreboard set entered_by = me where owner_team_id = p_team and entered_by is null;
  update scrim_rounds set entered_by = me where team_id = p_team and entered_by is null;
  update scrim_map_results set entered_by = me where team_id = p_team and entered_by is null;
  update player_round_stats set entered_by = me where owner_team_id = p_team and entered_by is null; get diagnostics k = row_count;
  return jsonb_build_object('games', g, 'rounds', r, 'vetoes', v, 'scrims', s, 'players', k);
end $$;
revoke all on function public.claim_old_data(uuid) from public, anon;
grant execute on function public.claim_old_data(uuid) to authenticated;
