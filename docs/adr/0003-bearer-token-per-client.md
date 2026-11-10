# One bearer token per Client instead of MCP OAuth

The server runs over streamable HTTP, and each Client (Claude Code, OpenCode, an autonomous Agent) authenticates with its own bearer token, sent as a request header. The config holds only the SHA-256 digest of the token. This deliberately skips the MCP authorization flow (OAuth 2.1 with dynamic client registration): the server has one Owner and a handful of Clients, many identity providers do not support dynamic client registration, and a per-Client token can be revoked on its own.
