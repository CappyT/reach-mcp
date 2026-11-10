# Curated tools grouped in toolsets, not a 1:1 map of the libraries

Each Platform exposes a curated set of tools, named with the Platform prefix (`reddit_search_posts`, `linkedin_get_profile`), about 10 to 20 per Platform. The tools are grouped in toolsets (read, monitor, publish, dm), and each Client enables only the toolsets it needs. go-reddit alone has about 150 exported operations, and every registered tool schema costs context in every Agent session, so a 1:1 map would spend tens of thousands of tokens before the first call and would expose many operations that were never verified live.

## Considered Options

- Generic cross-platform tools (`search`, `publish` with a `platform` argument): few tools, but one schema has to cover every Platform's differences.
- A dynamic dispatcher (`list_operations`, `call_operation`): minimal context, but more round trips and no typed schemas.
