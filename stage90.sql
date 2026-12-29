-- stage90.sql: negative trades
-- A negative trade: our team got a pick (whoever got it) and the other team killed one of ours within 10 seconds of it.
-- neg_traded is true on the player who died that way. Scrims keep it on each death (n) and need nothing here.
alter table public.player_round_stats add column if not exists neg_traded boolean;
