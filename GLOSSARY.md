# reach-mcp

An MCP server that lets AI agents read from and act on Platforms with the Owner's own Accounts, a dedicated Agent Account ([ADR 0010](docs/adr/0010-dedicated-agent-mailbox.md)), anonymous storefront Accounts ([ADR 0011](docs/adr/0011-anonymous-amazon-storefront.md)) and an anonymous YouTube Account ([ADR 0012](docs/adr/0012-anonymous-youtube-account.md)).

## Language

**Platform**:
A social network, content service, mail service or online store the server talks to, such as Reddit, LinkedIn, YouTube, a JMAP mail server or Amazon.
_Avoid_: Provider, network, integration, backend

**Account**:
One identity on one Platform, such as a Reddit username or a mailbox. It is an identity of the Owner, with three exceptions. The dedicated Agent Account of [ADR 0010](docs/adr/0010-dedicated-agent-mailbox.md) is a mailbox made for the Agents, not the Owner's own. An Amazon Account of [ADR 0011](docs/adr/0011-anonymous-amazon-storefront.md) is one storefront that the server reads as no one, without a credential. The YouTube Account `anonymous` of [ADR 0012](docs/adr/0012-anonymous-youtube-account.md) is the visitor without a login that every public YouTube tool runs as.
_Avoid_: Profile, user, login, session

**Owner**:
The single person whose Accounts the server acts with and who approves Write actions, except the Write actions of a dedicated Agent Account ([ADR 0010](docs/adr/0010-dedicated-agent-mailbox.md)).
_Avoid_: User, admin, tenant

**Agent**:
An AI program that calls the server's tools to do work for the Owner.
_Avoid_: Bot, assistant, consumer

**Client**:
A program that connects an Agent to the server and holds its own credential, such as Claude Code or OpenCode.
_Avoid_: Consumer, app, integration

**Toolset**:
A named group of tools that a Client enables as a whole, such as read, monitor, publish or dm.
_Avoid_: Tool group, module, scope

**Watch**:
A saved Platform target and filter, such as a subreddit or a job search, whose new items an Agent collects by polling.
_Avoid_: Monitor, subscription, alert, feed

**Read action**:
A tool call that only fetches data from a Platform and changes nothing visible to others.
_Avoid_: Query, fetch, GET

**Write action**:
A tool call that changes state on a Platform, such as a post, comment, vote, DM, connection request, or the creation or disabling of a Masked address.
_Avoid_: Mutation, action, post

**Approval**:
The Owner's explicit yes or no on one Write action before it reaches the Platform. A Write action on a dedicated Agent Account needs none ([ADR 0010](docs/adr/0010-dedicated-agent-mailbox.md)).
_Avoid_: Confirmation, consent, sign-off

**Pending write**:
A Write action that waits for an Approval.
_Avoid_: Draft, queued action, request

**Masked address**:
A throwaway address that the mail server makes for an Account, such as `shop.k3x9@example.test`. It only receives mail, and it counts towards the Account's quota until the Owner removes it, also after an Agent disables it.
_Avoid_: Alias, burner address, temporary address

**Plus address**:
The Account's own address with a tag after a plus sign, such as `agents+newsletter@example.test`. It needs no creation and costs no quota.
_Avoid_: Subaddress, tagged alias
