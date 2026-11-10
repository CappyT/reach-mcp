# reach-mcp

An MCP server that lets AI agents read from and act on social platforms with the owner's own accounts.

## Language

**Platform**:
A social network or content service the server talks to, such as Reddit or LinkedIn.
_Avoid_: Provider, network, integration, backend

**Account**:
One identity of the owner on one Platform, such as a Reddit username.
_Avoid_: Profile, user, login, session

**Owner**:
The single person whose Accounts the server acts with and who approves Write actions.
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
A tool call that changes state on a Platform, such as a post, comment, vote, DM or connection request.
_Avoid_: Mutation, action, post

**Approval**:
The Owner's explicit yes or no on one Write action before it reaches the Platform.
_Avoid_: Confirmation, consent, sign-off

**Pending write**:
A Write action that waits for an Approval.
_Avoid_: Draft, queued action, request
