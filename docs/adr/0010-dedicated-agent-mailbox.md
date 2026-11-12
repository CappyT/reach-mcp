# A dedicated Agent mailbox, with address Write actions outside the Approval

The mail Platform acts with a Stalwart account made for the Agents, such as `agents@example.test`, not with the Owner's personal mailbox. This is an exception to [ADR 0002](0002-personal-accounts-with-gated-writes.md). The Agents need a mailbox for signups and newsletters, not the Owner's inbox, and a wrong action there cannot land on the Owner's identity.

Creating and disabling a Masked address are Write actions: they change state on the Platform, and third parties see the effect. They run without an Approval, because they act only on the dedicated Agent Account. Each tool declares whether it is a Read action or a Write action, and the phase 2 gate exempts the Write actions of a dedicated Agent Account. Three limits replace the Approval:

- the Stalwart masked address quota of the Account;
- an Agent can disable only the addresses that its own Client created;
- the API key holds no permission to send mail or to destroy addresses.

## Considered Options

- The Owner's personal mailbox: the Agents would see the Owner's mail, and every address action would need an Approval, which slows each signup.
- An Approval on every address action: safe, but an Agent cannot complete a signup without the Owner.
