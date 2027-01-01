# A Telegram user session from a login, on one connection at a time

Telegram has no session cookie to copy from a browser, so the cookie import of [ADR 0007](0007-cookie-import-with-password-recovery.md) does not cover it. The Owner logs in with `reach-mcp account login telegram`: by QR code, or with `--phone` by phone number and code, and with the two-step password where the Account has one. The server then acts as a user session of the Owner, which the app shows under Settings > Devices. A bot account sees none of the chats of the Owner.

On 2027-01-01 the Owner decided to run this in spite of section 1.5 of the Telegram API terms, which forbids the use of Telegram data for AI, and in spite of the observation that Telegram puts on accounts that log in through unofficial clients.

## Login

- The command logs in inside its own process and hands the session over as `account import` does: through the admin socket to the running server, or with `--local` to the local folder. The admin socket is a Unix socket, so the command runs on the machine, or in the container, that uses the session later. Telegram sees one address for the login and for the calls. The prompts need a terminal, and the admin API needs no login protocol of its own.
- The login connection is closed before the import opens the next one. When the import fails, the command logs the new session out.
- The Owner creates an application on https://my.telegram.org and supplies its `api_id` and `api_hash` in a file, in `TELEGRAM_API_ID` and `TELEGRAM_API_HASH`, or at a prompt. The repository holds no pair, because the API terms require an own one and Telegram refuses the published sample. Only the login needs the `api_hash`. The server stores the `api_id` with the session and never sees the `api_hash`.
- `account import telegram` takes the export line of go-telegram, for a session that exists already.

## One connection at a time

Telegram revokes a session that two connections use at once, and only a new login brings it back.

- `serve` has one replica ([ADR 0006](0006-sqlite-on-pvc-single-replica.md)) and keeps its connection between calls until it is idle.
- Several `local` processes can share one folder. They take the platform lock for each call, and a process disconnects before it gives the lock back. The operating system frees the lock of a process that dies.
- An import checks its session on a connection of its own, so no call runs next to it.
- One session belongs in one place: a line that is imported in `serve` and in a local folder puts two processes without a common lock on the same session. Each place gets its own login.

## Toolsets

- Chats are private, so all tools that list, read, search or send in them are in the toolset `dm`. This includes groups and channels that the Account reads as a member.
- The toolset `read` takes a channel only by its public username. The server refuses an id or a private link before it sends a request, and it checks that the answer is a public channel. A public search leaves out the contacts, because their names are those that the Owner saved, and a post that a contact wrote or that came from one shows the username without the name. The statistics of a channel without a username are therefore not available.
- A post in a channel is public content under the name of the Owner, so it has its own tools in the toolset `publish`, next to the edit of the profile. The tools of `dm` refuse a channel and the tools for posts refuse every other chat. The grant to write in chats does not include publishing.
- The Owner decided to hide the content of the two chats that send login codes: the service chat, user 777000, whose codes open the Account on another device, and "Verification Codes", user 489000, whose codes open accounts on other services. Their messages, also as a forward or a quote in another chat, show a fixed note in every tool and in every Approval, and a search leaves them out. A quote whose origin is not readable shows a note too. Two cases are not hidden, because nothing marks them: a copy of the text without the mark of a forward, and a forward from Verification Codes to a chat other than Saved Messages, which names only the other service as its author.

A write carries a random id that Telegram accepts once. When the answer to a send is lost, the server repeats it one time with the same id. When that gives no answer either, the Agent learns that the result is unknown and that it must look before it sends again.

## Considered Options

- A lock that a local process keeps while its connection is idle: it saves the reconnect, but the other process waits for the whole idle time. A reconnect with a stored key takes a few round trips, which is little next to 30 calls per minute.
- A login inside the server, with the prompts sent through the admin socket: the same address for Telegram, but a protocol with several steps for one command, and the `api_hash` in the server.
- A login on another machine and an import of its line: it works, but the session changes its address right after the login, and the line passes through a file or a clipboard.
- A built-in `api_id`: no step on my.telegram.org, but the API terms forbid it.
- Channel posts in the toolset `dm`: one send tool for all chats, but a Client that may answer a friend could also publish.
