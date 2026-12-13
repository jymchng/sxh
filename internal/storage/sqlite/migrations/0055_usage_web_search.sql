-- 0055_usage_web_search.sql — the web searches a model request ran on
-- the provider's side (Anthropic usage.server_tool_use.web_search_requests):
-- Claude Code's modelUsage.webSearchRequests (fact 15:7).
ALTER TABLE usage_records ADD COLUMN web_search_requests INTEGER NOT NULL DEFAULT 0;
