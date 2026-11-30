-- stage57: deck boxes the owner has turned off for everyone else ("Temporarily unavailable")
alter table public.site_settings add column if not exists off_boxes text[] not null default '{}';
