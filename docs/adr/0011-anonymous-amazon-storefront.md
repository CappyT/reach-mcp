# An anonymous Amazon storefront as an Account

The amazon Platform reads one Amazon storefront as no one: an anonymous session of the Android shopping app, with no login and no cookie from the Owner. The config defines each Amazon Account as a name and a marketplace, such as `it` on `IT`. This is the second exception to [ADR 0002](0002-personal-accounts-with-gated-writes.md), after the dedicated Agent mailbox of [ADR 0010](0010-dedicated-agent-mailbox.md). Agents search products and read product pages to compare prices, which needs no identity. An anonymous Account also puts no Amazon account of the Owner at risk.

An Amazon Account takes no credential, so `reach-mcp account import amazon` is refused. Its tools are Read actions only. The config accepts a marketplace only after go-amazon parses that storefront cleanly; today that is `IT`.

The Account is one storefront, not one marketplace argument on a shared Account. Grants, default Accounts, the per-Account throttle and `reach-mcp account list` all key on the Account, so a storefront fits them without a second path. A sign-in cookie also belongs to one Amazon domain, so a later signed-in change can import it into the same Account, and a grant on `amazon/it` keeps its meaning.

## Considered Options

- The Owner's own Amazon account: it gives orders and wishlists, but a signed-out cookie returns empty lists without an error, and a bot flag would land on the Owner's account.
- One Amazon Account with a `marketplace` argument on every tool: it needs its own validation and throttle key, and it stops being one identity when sign-in arrives.
