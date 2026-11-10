# Personal Accounts, with an allowlist and an Approval on every Write action

Agents act with the Owner's personal Accounts, not with dedicated agent accounts, so that they see the Owner's feeds, inbox and network. A wrong Write action therefore lands on the Owner's real identity. To contain that, a Write action runs only when config enables that tool for that Account and the Owner gives an Approval: through MCP elicitation when the Client supports it, otherwise as a Pending write announced by an ntfy push with Approve and Reject.

## Considered Options

- Dedicated agent accounts: no risk to the personal identity, but no personal feeds, inbox or network.
- Allowlist only, without Approval: faster for autonomous Agents, but no human check before a post goes out under the Owner's name.
