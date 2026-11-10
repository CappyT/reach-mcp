# Platform traffic uses the default egress of the host

Requests to Platforms leave through the default egress of the machine or cluster that runs the server, with no proxy configured in the server. The best place to run it is behind the line that the Owner's own devices use: Reddit and LinkedIn then see a new device for the personal Accounts, but not a new origin. The egress IP must stay stable, so each Account keeps one consistent origin. A cluster whose nodes leave through different addresses breaks that, so check the egress of every node before you import an Account.

## Considered Options

- A per-Account SOCKS5 proxy: go-reddit supports it below the uTLS handshake (`reddit.WithDialer`, `transport.SOCKS5Dialer`), but the network of the host already solves the case.
- Paid residential proxy: residential, but shared and rotating, so less consistent for a personal Account.
