# Watches are polled by Agents, not run by the server

Monitoring uses Watches: the server stores each Watch with its cursor, and a poll returns only the items that are new since the previous poll. The server never runs a Watch by itself. Scheduling stays with the Agent (a cron job, `/loop`), so the server is not a scheduler and spends an Account's rate limit only when an Agent asks.

## Considered Options

- Server-run Watches that push new items (ntfy or MCP resource subscriptions): more autonomous, but the server becomes a scheduler and consumes rate limit with no Agent listening.
- No Watch concept, only a `since` filter: every Agent has to keep its own cursor and deduplicate.
