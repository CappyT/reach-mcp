# reach-mcp

An MCP server that gives AI Agents curated tools on the Owner's own Platform Accounts, on a dedicated Agent Account ([ADR 0010](docs/adr/0010-dedicated-agent-mailbox.md)) and on anonymous Amazon storefront Accounts ([ADR 0011](docs/adr/0011-anonymous-amazon-storefront.md)). [`GLOSSARY.md`](GLOSSARY.md) defines the terms.

## Config

`reach-mcp serve --config <file>` reads one YAML file. The server reads it only at start, so a change needs a restart.

```yaml
mail:
  session_url: https://mail.example.com/jmap/session
  accounts:
    - name: agents
      address: agents@example.test
      api_key_env: MAIL_API_KEY
      masked_quota: 50
amazon:
  accounts:
    - name: it
      marketplace: IT
clients:
  - name: claude-code
    token_sha256: "d15b97b10e14b8861eaef70a7eb0c7741daef8e83bd8f7e9b117a8a34b6cc1bb"
    accounts: ["reddit/JDoe42", "linkedin/jane-doe", "instagram/brand", "amazon/it"]
    toolsets: [read]
  - name: watcher
    token_sha256: "7d860e0693ddd6ba617a8ddee809bd80804097fcf797ff3856f3a9ced23caace"
    accounts: ["reddit/JDoe42", "reddit/JDoe42_alt", "mail/agents"]
    default_accounts:
      reddit: JDoe42
    toolsets: [read, addresses]
  - name: opencode
    token_sha256: "60d3a99d03d451ccf71d719eb9bec79a28ab8b8d37591b5abac19727193eb1ed"
    accounts: []
    toolsets: []
limits:
  rate_per_minute: 60
  burst: 20
  max_wait: 10s
  call_deadline: 25s
  body_cut: 4000
```

`mail` configures the mail Platform. The section is optional. Without it the server has no mail tools, and a `mail/<name>` grant fails the config load:

- `session_url`: the absolute `http` or `https` URL of the JMAP session resource, with a host and without user info.
- `accounts`: at least one mail Account, each with:
  - `name`: `[a-z0-9-]+`, unique. It is a free label for the grant.
  - `address`: the bare email address of the mailbox that the API key belongs to (`name@domain`, without a display name or spaces), unique. On every call the server compares it with the `username` of the JMAP session, ignoring case. A key of another mailbox fails the call with `internal:`.
  - `api_key_env`: the name of the environment variable that holds the API key, `[A-Z_][A-Z0-9_]*`, unique. The config never holds the key.
  - `masked_quota`: 1 to 10000. Set it to the `maxMaskedAddresses` quota of the mailbox. `mail_list_addresses` shows it as the maximum, because the key cannot read the quota.

`amazon` configures the Amazon Platform. An Amazon Account is one anonymous storefront and takes no credential ([ADR 0011](docs/adr/0011-anonymous-amazon-storefront.md)). The section is optional. Without it the server has no Amazon tools, and an `amazon/<name>` grant fails the config load:

- `accounts`: at least one Amazon Account, each with:
  - `name`: `[a-z0-9-]+`, unique. It is a free label for the grant.
  - `marketplace`: the storefront designator. The server accepts `IT` only, the one storefront that go-amazon parses cleanly. Each marketplace appears once.

`clients` lists every Client that may connect:

- `name`: the Client name, `[a-z0-9-]+`, unique.
- `token_sha256`: the SHA-256 hex digest of the Client's bearer token. Make it with `reach-mcp token hash < token-file`. The plain token stays in the Client's own settings.
- `accounts`: the granted Accounts, each as `<platform>/<account>`, with the exact case of the Account name. A `reddit/<account>`, `linkedin/<account>` or `instagram/<account>` grant may name an Account that is not imported yet. The name of a LinkedIn or Instagram Account is a free label, `[a-z0-9-]+`, and the import uses the same label. A `mail/<account>` or `amazon/<account>` grant must name an Account that the `mail` or `amazon` section defines.
- `default_accounts`: per Platform, the Account a call uses when it gives no `account`. It is required when the Client has more than one Account on a Platform, and it must name a granted Account.
- `toolsets`: the granted Toolsets. `read` holds the tools that fetch content, among them `amazon_search`, `amazon_get_product`, `reddit_get_user_comments`, `reddit_get_post_requirements` and `reddit_get_wiki`. It also holds the tools that read private data of a Reddit Account: `reddit_get_inbox`, `reddit_list_subscriptions`, and `reddit_get_post_stats` and `reddit_get_comment_stats`, which read the analytics of the Account's own posts and comments. The nine LinkedIn tools are in `read` too:
  - `linkedin_get_feed`, `linkedin_get_post`, `linkedin_get_comments`, `linkedin_get_profile`, `linkedin_get_member_posts` and `linkedin_search` read what the Account can see on LinkedIn;
  - `linkedin_get_notifications` reads the notifications of the Account and does not mark them as seen;
  - `linkedin_get_post_stats` and `linkedin_get_content_stats` read the analytics of the Account's own posts.

  The nine Instagram tools are in `read` as well:
  - `instagram_get_profile`, `instagram_get_user_posts`, `instagram_get_post`, `instagram_get_comments` and `instagram_search` read what the Account can see on Instagram;
  - `instagram_get_notifications` reads the notifications of the Account and does not mark them as seen;
  - `instagram_get_post_stats`, `instagram_get_account_stats` and `instagram_get_audience_stats` read the analytics of the Account's own posts, profile and followers. They need a business or creator account.

  `addresses` holds `mail_list_addresses` and the two address Write actions of the mail Platform, `mail_create_address` and `mail_disable_address`.

A Client sees a tool only when its Toolset is granted and the Client has at least one Account on the tool's Platform. In the example, `opencode` sees no tool.

`limits` sets the per-Account throttling and the tool call limits. Each key is optional, and the example shows the defaults:

- `rate_per_minute` and `burst`: the request bucket of each Account. A LinkedIn Account gets at most 30 calls per minute with a burst of 20, an Instagram Account at most 30 with a burst of 10, and a lower value here still applies.
- `max_wait`: the longest wait for a bucket token before a call fails with `rate_limited:`.
- `call_deadline`: the time limit of one tool call.
- `body_cut`: the number of characters after which a post or comment body, or a product description, is cut.

The server refuses to start on an unknown key, a duplicate Client name, an unknown Toolset, a malformed Account, a default Account outside the grant, or a missing default Account. It also refuses to start in these mail cases:

- a `mail` section with a missing or malformed `session_url`, or without Accounts;
- a mail Account with a bad `name`, `address`, `api_key_env` or `masked_quota`, or with a `name`, `address` or `api_key_env` that another mail Account already uses;
- a `mail/<account>` grant on an Account that the config does not define, or any `mail/<account>` grant when the config has no `mail` section;
- an `api_key_env` variable that is unset or empty. The error names the Account and the variable.

It refuses to start in these Amazon cases:

- an `amazon` section without Accounts;
- an Amazon Account with a bad `name`, a `marketplace` other than `IT`, or a `name` or `marketplace` that another Amazon Account already uses;
- an `amazon/<account>` grant on an Account that the config does not define, or any `amazon/<account>` grant when the config has no `amazon` section.

## Build

`go-reddit`, `go-jmap`, `go-amazon`, `go-linkedin` and `go-instagram` are private modules. `GOPRIVATE` makes Go fetch them straight from GitHub, so a local build needs read access to `CappyT/go-reddit`, `CappyT/go-jmap`, `CappyT/go-amazon`, `CappyT/go-linkedin` and `CappyT/go-instagram`:

```sh
export GOPRIVATE='github.com/CappyT/*'
go build ./cmd/reach-mcp
go test -race ./...
```

The image fetches each private module over SSH with a read-only deploy key on that repo. The build secrets are `goreddit_key`, `gojmap_key`, `goamazon_key`, `golinkedin_key` and `goinstagram_key`:

```sh
docker build --secret id=goreddit_key,src=<key file> --secret id=gojmap_key,src=<key file> \
  --secret id=goamazon_key,src=<key file> --secret id=golinkedin_key,src=<key file> \
  --secret id=goinstagram_key,src=<key file> -t reach-mcp .
docker run --rm reach-mcp --help
```

GitHub ties an SSH session to the first deploy key that it accepts, so one `ssh -i` command cannot serve two repos. Each private module has its own SSH host alias (`github-goreddit`, `github-gojmap`, `github-goamazon`, `github-golinkedin`, `github-goinstagram`) with its own `IdentityFile` and `IdentitiesOnly yes`, and its own rewrite, for example `git config url."git@github-gojmap:CappyT/go-jmap".insteadOf "https://github.com/CappyT/go-jmap"`. The Dockerfile and the CI jobs use this setup.

CI (`.github/workflows/ci.yaml`) runs `gofmt`, `go vet` and `go test -race` on every push. On a `v*` tag it pushes `ghcr.io/cappyt/reach-mcp:<tag>`. The Actions secrets `GOREDDIT_DEPLOY_KEY`, `GOJMAP_DEPLOY_KEY`, `GOAMAZON_DEPLOY_KEY`, `GOLINKEDIN_DEPLOY_KEY` and `GOINSTAGRAM_DEPLOY_KEY` hold the private halves of the deploy keys.

## Operations

`serve` takes `--config`, `--db`, `--admin-socket`, `--listen` and `--log-level` (`debug`, `info`, `warn` or `error`; default `info`). At `debug` it logs one `reddit call` line per Reddit request, one `linkedin call` line per go-linkedin call, one `instagram call` line per go-instagram call, one `mail call` line per mail request and one `amazon call` line per Amazon tool call. A `linkedin call` line holds `account`, `op` (the go-linkedin function), `ok`, `status` and `rate_limited`. Its `status` is the HTTP code of a refusal, or 0. An `instagram call` line holds the same fields, and its `op` is the go-instagram function. A `mail call` line holds `account`, `op` (the tool name), `ok` and `rate_limited`. An `amazon call` line holds the same fields and `status`: the HTTP code of a failed answer, 200 on success, or 0 for an error without an HTTP answer. `ok` and `status` describe the answer of Amazon, not the tool result: a page that the parser does not recognize logs `ok` and 200, and the tool fails with `upstream:`.

The admin commands talk to the running server over its admin Unix socket. In the cluster, run them in the pod:

```sh
# Import a Reddit Account from a reddit_session cookie (stdin, or --cookie-file).
kubectl exec -i -n reach-mcp reach-mcp-0 -- /reach-mcp account import reddit --account JDoe42 < cookie

# Import a LinkedIn Account from the value of its li_at cookie, under the label of the grant.
kubectl exec -i -n reach-mcp reach-mcp-0 -- /reach-mcp account import linkedin --account jane-doe < cookie

# Import an Instagram Account from its Cookie header line, under the label of the grant.
# The line is: sessionid=...; csrftoken=...; ds_user_id=...; mid=...
kubectl exec -i -n reach-mcp reach-mcp-0 -- /reach-mcp account import instagram --account brand < cookies

# List the Accounts, with dead_since for an Account whose session or API key the Platform rejected.
kubectl exec -n reach-mcp reach-mcp-0 -- /reach-mcp account list
```

A Reddit Account with `dead_since` needs a new import. Take the cookie from a dedicated login: a private browser window, closed without logging out, so the browser and the server never share one rotating cookie.

A LinkedIn Account with `dead_since` also needs a new import. The server marks it when LinkedIn rejects the session or asks for a verification, and then sends no request for it. After a request for verification, complete it in a browser first. A label stays bound to the member of its first import, so a cookie of another member answers 409.

When LinkedIn answers 429 or 999, every call of the Account fails with `rate_limited:` for the time in `Retry-After`, or for one hour without that header. An import under that label sends nothing during this hold and answers 503. A restart ends the hold.

An Instagram import takes the cookies of a logged-in browser session as one `Cookie` header line. `sessionid` and `csrftoken` are required. The server also keeps `ds_user_id`, `mid`, `ig_did`, `rur` and `datr`, and drops every other cookie. Instagram rotates cookies in its answers, and the server saves each rotation. Take the line from a dedicated login, as for Reddit.

An Instagram Account with `dead_since` needs a new import. The server marks it when Instagram rejects the session or asks for a verification, and then sends no request for it. After a request for verification, complete it in the app or in a browser first. A label stays bound to the user of its first import, so cookies of another user answer 409.

When Instagram answers 429 or blocks the actions of the Account (`feedback_required`), every call of the Account fails with `rate_limited:` for one hour. An import under that label sends nothing during this hold and answers 503. A restart ends the hold.

A mail Account with `dead_since` has an API key that Stalwart rejected. The server then sends no request for that Account until the next restart. `account import` does not apply to mail: it answers 405, because a mail API key comes only from the environment. Rotate the key as below.

An Amazon Account is never dead: it has no credential. `account import` answers 405 for it. After a 429 or 503 that survives the two retries of go-amazon, the Account fails every call with `rate_limited:` for 60 s, then starts a new anonymous session.

To rotate a Client token:

1. Make a new token, for example `openssl rand -base64 32 | tr -d '\n' > token`.
2. Put its digest, `reach-mcp token hash < token`, in the Client's `token_sha256` in the ConfigMap. Reloader restarts the pod, and the old token stops working.
3. Put the new token in the Client's settings and in the secret store.

To rotate a mail API key:

1. In the Stalwart WebUI, make a new API key for the mailbox of the Account, with only the permissions the mail tools use: `authenticate`, `jmapMailboxGet`, `jmapEmailGet`, `jmapEmailQuery`, `sysMaskedEmailGet`, `sysMaskedEmailCreate` and `sysMaskedEmailUpdate`. The key must not send mail.
2. Put the new key in the secret store (`/reach-mcp/MAIL_API_KEY`). The ExternalSecret updates the Secret that `api_key_env` reads, and Reloader restarts the pod. The `dead_since` mark ends with the restart.
3. Check that `reach-mcp account list` shows the mail Account without `dead_since`, then revoke the old key in the WebUI.
