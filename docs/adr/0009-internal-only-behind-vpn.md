# Internal only, reached through a private network

The server is made for a private network: it has no public route, and Clients outside that network reach it through a VPN. A reverse proxy or gateway in front of it terminates TLS. The server holds the Owner's personal Accounts, so the network boundary is a second layer on top of the per-Client bearer tokens. The cost: an Approval from a phone works only while its VPN is up.

## Considered Options

- Public hostname with bearer tokens and a ban list: reachable from anywhere, but one leaked token is enough from the whole Internet.
- Internal MCP endpoint with a public approval callback only: smaller exposure than a public server, but two ingress paths to secure.
