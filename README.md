# reach-mcp

An MCP server that lets AI agents use your Reddit, LinkedIn, Instagram and email accounts, and search Amazon.

It runs on your own computer. Your accounts stay there, and it talks directly to each platform. You can also [host it](#host-it-for-several-clients) for several clients.

Reddit, LinkedIn and Instagram work through the session cookies of your browser, on unofficial APIs. They can break without notice, and a platform can restrict an account that it sees as automated. The server limits the request rate of each account.

## Tools

| Platform | Read | Analytics of your own account | Write |
| --- | --- | --- | --- |
| Reddit | feed, posts, comments, search, users, subreddits, wiki, posting requirements, inbox, subscriptions, chats | posts, comments | posts, comments, chat messages, name and bio |
| LinkedIn | feed, posts, comments, search, profiles, member posts, notifications, private messages | posts, overall content | posts, reposts, comments, private messages, headline, About text, positions, education, skills and certifications |
| Instagram | profiles, posts, comments, search, notifications, private messages | posts, account, audience (business or creator account) | posts, captions, comments, private messages, name and bio |
| Mail (Stalwart) | messages, search, masked addresses | | masked addresses |
| Amazon | product search, product details (amazon.it only, no login) | | |

The write tools are off until you enable them. When they are on, you approve each write before it goes out. The two mail tools that create and disable masked addresses need no approval.

An Instagram post takes its pictures from public https URLs, as JPEG or PNG. The server cannot read a picture from your disk, and it does not rotate or resize one.

Instagram can end a session that you imported from browser cookies when a tool writes with it. In our live test it refused the first profile edit and then rejected the cookies for reads too. Enable the Instagram write tools only on an account that you can log in to again.

## Use it on your computer

On a Mac with an Apple chip, download the program and add it to Claude Code:

```sh
mkdir -p ~/.local/bin
curl -fL -o ~/.local/bin/reach-mcp \
  https://github.com/CappyT/reach-mcp/releases/latest/download/reach-mcp-darwin-arm64
chmod +x ~/.local/bin/reach-mcp
claude mcp add --scope user reach -- ~/.local/bin/reach-mcp local
```

For another computer, change the end of the address: `darwin-amd64` (Intel Mac), `linux-amd64`, `linux-arm64`, `windows-amd64.exe` or `windows-arm64.exe`. All files are on the [releases page](https://github.com/CappyT/reach-mcp/releases).

For Claude Desktop, add this to `claude_desktop_config.json`, with the full path of the program:

```json
{
  "mcpServers": {
    "reach": {
      "command": "/Users/jane/.local/bin/reach-mcp",
      "args": ["local"]
    }
  }
}
```

The client starts and stops the server. Amazon search works at once, and the other tools appear when you add an account.

### Add an account

Log in from a private browser window, copy the cookies into a file, then close the window without logging out. If reach-mcp and your browser share a session, one of them can lose it.

```sh
~/.local/bin/reach-mcp account import reddit --account JDoe42 --local < cookie
```

| Platform | `--account` | Content of the cookie file |
| --- | --- | --- |
| `reddit` | your username | value of `reddit_session` |
| `linkedin` | a name you choose | value of `li_at` |
| `instagram` | a name you choose | `sessionid=...; csrftoken=...; ds_user_id=...; mid=...` |

Delete the file and restart the MCP client to see the new tools. If you import new cookies for an account that is already there, no restart is needed.

To see your accounts, run `~/.local/bin/reach-mcp account list --local`. If one has `dead_since`, the platform rejected its session: import new cookies.

The cookies are in `~/Library/Application Support/reach-mcp` on macOS, `~/.config/reach-mcp` on Linux and `%LocalAppData%\reach-mcp` on Windows. They are not encrypted. On macOS and Linux only your user can read them. On Windows they have the permissions of the folder they are in. Delete the folder to remove them.

You can open several sessions of your client at once: they share the accounts. The request rate is limited per session, so many busy sessions send more requests.

### Let it write

The local server only reads. To add the tools that post, send messages and edit profiles, start it with `--write`:

```sh
claude mcp remove --scope user reach
claude mcp add --scope user reach -- ~/.local/bin/reach-mcp local --write
```

Before each write, the server asks you through the MCP client and shows the full text, the account and the recipient. Nothing goes out until you accept. The client must support MCP elicitation, as Claude Code does. In a client without it, every write fails with `not_approved`.

### Add a mailbox

Mail works with a [Stalwart](https://stalw.art) server. In the folder above, write a `config.yaml` with only the `mail` section of the [example](#config). Then give the API key of the mailbox to the server:

```sh
claude mcp remove --scope user reach
claude mcp add --scope user reach -e MAIL_API_KEY="$MAIL_API_KEY" -- ~/.local/bin/reach-mcp local
```

The local server can read mail. The tools that manage masked addresses need the hosted server.

### Run it in Docker

The image is for amd64 only. The accounts are in the volume `reach-mcp`.

```sh
claude mcp add --scope user reach -- \
  docker run --rm -i -v reach-mcp:/home/nonroot ghcr.io/cappyt/reach-mcp:v0.9.0 local

docker run --rm -i -v reach-mcp:/home/nonroot ghcr.io/cappyt/reach-mcp:v0.9.0 \
  account import reddit --account JDoe42 --local < cookie
```

## Host it for several clients

`serve` is an HTTP server that runs all the time. Each MCP client gets its own token, and you choose which accounts and tools it can use. Write a `config.yaml` as shown in [Config](#config), then:

```sh
mkdir data
docker run -d --name reach-mcp \
  --user "$(id -u):$(id -g)" \
  -p 127.0.0.1:8080:8080 \
  -e MAIL_API_KEY \
  -v ./config.yaml:/etc/reach-mcp/config.yaml:ro,Z \
  -v ./data:/data:Z \
  --tmpfs /run/reach-mcp:mode=1777 \
  ghcr.io/cappyt/reach-mcp:v0.9.0 serve
```

Leave out `MAIL_API_KEY` if the config has no `mail` section. The MCP endpoint is `http://localhost:8080/mcp`, and `/healthz` is the health check. The server has no TLS: keep it on a private network or behind a reverse proxy.

```sh
claude mcp add --transport http reach http://localhost:8080/mcp \
  --header "Authorization: Bearer $(cat token)"
```

Import cookies while the server runs, with the same [cookie files](#add-an-account):

```sh
docker exec -i reach-mcp /reach-mcp account import reddit --account JDoe42 < cookie
docker exec reach-mcp /reach-mcp account list
```

If a mail account has `dead_since`, replace the API key and restart the server.

## Config

The hosted server needs this file. The local server uses only `mail`, `amazon` and `limits`, and works without a file.

```yaml
# Optional. A mailbox on a Stalwart server, read over JMAP.
mail:
  session_url: https://mail.example.com/jmap/session
  accounts:
    - name: agents
      address: agents@example.test
      api_key_env: MAIL_API_KEY # environment variable that holds the key
      masked_quota: 50          # masked address quota of the mailbox

# Optional. IT is the only marketplace that works today.
amazon:
  accounts:
    - name: it
      marketplace: IT

# Optional. How you approve a write of a client that cannot ask you itself.
approvals:
  public_url: https://reach.example.com # address of this server for your phone
  ntfy:
    url: https://ntfy.sh
    topic: reach-3f9c1b
    token_env: NTFY_TOKEN # optional: environment variable that holds the token

# One entry per MCP client. Accounts are <platform>/<name>.
clients:
  - name: claude-code
    token_sha256: "d15b97b10e14b8861eaef70a7eb0c7741daef8e83bd8f7e9b117a8a34b6cc1bb"
    accounts: ["reddit/JDoe42", "linkedin/jane-doe", "instagram/brand", "amazon/it"]
    toolsets: [read, dm, publish]
    writes: # the tools that may write as each account, after your approval
      reddit/JDoe42: [reddit_create_post, reddit_create_comment]
  - name: watcher
    token_sha256: "7d860e0693ddd6ba617a8ddee809bd80804097fcf797ff3856f3a9ced23caace"
    accounts: ["reddit/JDoe42", "reddit/JDoe42_alt", "mail/agents"]
    default_accounts: # required with two accounts on the same platform
      reddit: JDoe42
    toolsets: [read, addresses]
  - name: opencode
    token_sha256: "60d3a99d03d451ccf71d719eb9bec79a28ab8b8d37591b5abac19727193eb1ed"
    accounts: ["amazon/it"]
    toolsets: [read]

# Optional. These are the defaults. LinkedIn and Instagram never go above
# 30 requests per minute.
limits:
  rate_per_minute: 60 # per account
  burst: 20
  max_wait: 10s       # longest wait for a free slot
  call_deadline: 25s
  body_cut: 4000      # characters kept of a long text
```

The toolsets are:

| Toolset | Tools |
| --- | --- |
| `read` | read everything except private messages |
| `dm` | read private messages, and send them |
| `publish` | posts, comments and profile edits |
| `addresses` | create and disable masked email addresses |

### Writes and approvals

A tool that writes needs its toolset and an entry in `writes`. Then each call needs your approval:

- A client that supports MCP elicitation shows you the question itself.
- For any other client, the server sends a push to the [ntfy](https://ntfy.sh) topic of `approvals`. The push shows the full text and has the buttons Approve and Reject. The agent gets an id and reads the outcome later with `reach_get_pending_write`. A write expires after 24 hours.
- Without an `approvals` section, those clients cannot write.

The link in the push approves the write without a login, so whoever can read the topic can approve. Use a topic with access control, or a name that nobody can guess. The buttons call `public_url` from your phone, so the phone must reach it.

The two tools for masked addresses need no approval.

Make a token for each client and put its hash in `token_sha256`:

```sh
openssl rand -base64 32 | tr -d '\n' > token
docker run --rm -i ghcr.io/cappyt/reach-mcp:v0.9.0 token hash < token
```

The server reads the config only at start. Restart it after a change.

## Build

The platform libraries (`go-reddit`, `go-linkedin`, `go-instagram`, `go-jmap` and `go-amazon`, all under `CappyT`) are private Go modules. Without access to them you cannot build the server: use a release.

```sh
export GOPRIVATE='github.com/CappyT/*'
go build ./cmd/reach-mcp
go test -race ./...
```

The Docker build takes one read-only deploy key per library:

```sh
docker build -t reach-mcp \
  --secret id=goreddit_key,src=keys/go-reddit \
  --secret id=golinkedin_key,src=keys/go-linkedin \
  --secret id=goinstagram_key,src=keys/go-instagram \
  --secret id=gojmap_key,src=keys/go-jmap \
  --secret id=goamazon_key,src=keys/go-amazon .
```
