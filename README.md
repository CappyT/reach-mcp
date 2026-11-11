# reach-mcp

An MCP server that gives AI Agents curated tools on the Owner's own Platform Accounts. [`GLOSSARY.md`](GLOSSARY.md) defines the terms.

## Config

`reach-mcp serve --config <file>` reads one YAML file. The server reads it only at start, so a change needs a restart.

```yaml
clients:
  - name: claude-code
    token_sha256: "d15b97b10e14b8861eaef70a7eb0c7741daef8e83bd8f7e9b117a8a34b6cc1bb"
    accounts: ["reddit/JDoe42"]
    toolsets: [read]
  - name: watcher
    token_sha256: "7d860e0693ddd6ba617a8ddee809bd80804097fcf797ff3856f3a9ced23caace"
    accounts: ["reddit/JDoe42", "reddit/JDoe42_alt"]
    default_accounts:
      reddit: JDoe42
    toolsets: [read]
  - name: opencode
    token_sha256: "60d3a99d03d451ccf71d719eb9bec79a28ab8b8d37591b5abac19727193eb1ed"
    accounts: []
    toolsets: []
limits:
  rate_per_minute: 30
  burst: 10
  max_wait: 10s
  call_deadline: 25s
  body_cut: 4000
```

`clients` lists every Client that may connect:

- `name`: the Client name, `[a-z0-9-]+`, unique.
- `token_sha256`: the SHA-256 hex digest of the Client's bearer token. Make it with `reach-mcp token hash < token-file`. The plain token stays in the Client's own settings.
- `accounts`: the granted Accounts, each as `<platform>/<account>`, with the exact case of the Account name. A grant may name an Account that is not imported yet.
- `default_accounts`: per Platform, the Account a call uses when it gives no `account`. It is required when the Client has more than one Account on a Platform, and it must name a granted Account.
- `toolsets`: the granted Toolsets. The only Toolset is `read`.

A Client sees a tool only when its Toolset is granted and the Client has at least one Account on the tool's Platform. In the example, `opencode` sees no tool.

`limits` sets the per-Account throttling and the tool call limits. Each key is optional, and the example shows the defaults:

- `rate_per_minute` and `burst`: the request bucket of each Account.
- `max_wait`: the longest wait for a bucket token before a call fails with `rate_limited:`.
- `call_deadline`: the time limit of one tool call.
- `body_cut`: the number of characters after which a post or comment body is cut.

The server refuses to start on an unknown key, a duplicate Client name, an unknown Toolset, a malformed Account, a default Account outside the grant, or a missing default Account.
