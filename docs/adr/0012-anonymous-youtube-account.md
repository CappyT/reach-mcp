# An anonymous YouTube Account next to the Owner's

YouTube has two kinds of Account. The Account `anonymous` always exists: it has no login, no cookie and no config section. The Accounts of the Owner come from a cookie import, as [ADR 0007](0007-cookie-import-with-password-recovery.md) describes. The anonymous one is the third exception to [ADR 0002](0002-personal-accounts-with-gated-writes.md), after the dedicated Agent mailbox of [ADR 0010](0010-dedicated-agent-mailbox.md) and the Amazon storefront of [ADR 0011](0011-anonymous-amazon-storefront.md).

The tools split the same way. A public tool (search, video, transcript, comments, channel, playlist) always runs as the anonymous Account, whatever Account the Client has. An ordinary read needs no identity, so it does not put the Owner's session at risk of a bot check, does not enter the watch history and does not use the Owner's request budget. All other tools need an Account of the Owner.

These rules follow from that:

- A grant on any YouTube Account gives the public tools. A grant on `youtube/anonymous` alone gives only these.
- A public tool takes no `account` argument, because the argument has no effect.
- A tool of an Account refuses the anonymous one, and a Client without an Account of the Owner does not see it. The config refuses a `writes` entry for `youtube/anonymous`.
- The anonymous Account does not count when a call names no Account. A Client with `youtube/anonymous` and one Account of the Owner needs no default Account.
- The anonymous Account has its own throttle with the config limits. A bot check holds it for a short time, because it concerns the address of the server. An Account of the Owner gets at most 30 requests per minute with a burst of 10.
- `reach-mcp account list` shows the anonymous Account, and an import under the name `anonymous` is refused.

An Approval follows the same split. The title of the video and the comment that gets an answer come from the anonymous Account, so an Agent cannot comment on a private video. The comment that an edit or a deletion changes comes from the session of the Owner, because only that answer tells who wrote it.

## Considered Options

- Public tools on the granted Account: one rule for all tools, but each search spends the Owner's session, and a bot check on it stops the account tools.
- An `account` argument on the public tools, with the anonymous Account as the default: an Agent that fills the argument by habit spends the Owner's session.
- A config section for the anonymous Account, as Amazon has: YouTube has nothing to configure, and `reach-mcp local` would need a file or a second default.
