# One MCP server with an adapter per Platform

The server is a single Go binary that imports each Platform's client library (`github.com/CappyT/go-reddit`, `go-linkedin`) as a Go module and wraps it in one adapter package per Platform; config enables each Platform. Client authentication, the write gate and throttling then exist once for every Platform, and the client libraries stay free of MCP code.

## Considered Options

- One MCP server inside each library repo: duplicates auth, the write gate and throttling per Platform.
- Exec wrappers around the CLIs (`redditctl`): loses the typed models and pays one process per call.

## Consequences

The client libraries are private repos, so every build, including CI, needs `GOPRIVATE=github.com/CappyT/*` and a git token.
