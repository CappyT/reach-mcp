# Personal Accounts, with an allowlist and an Approval on every Write action

Agents act with the Owner's personal Accounts, not with dedicated agent accounts, so that they see the Owner's feeds, inbox and network. A wrong Write action therefore lands on the Owner's real identity. To contain that, a Write action runs only when config enables that tool for that Account and the Owner gives an Approval: through MCP elicitation when the Client supports it, otherwise as a Pending write announced by an ntfy push with Approve and Reject.

An Approval covers one target. A username can get another owner and the address of a picture can serve another one, up to 10 minutes later with elicitation and up to 24 hours later with a Pending write. Such a tool looks its arguments up once, before the question. The server keeps the result, the pin, with the Approval or with the Pending write: the id of the user, the chat, the post or the channel, and the SHA-256 of each picture. The write acts on the target in the pin only. No Client sees or sets a pin, and a write that needs one and has none does not run.

An edit replaces the text that the Owner saw, and no other one. The Owner can change a text by hand after the Approval, and an edit would delete that change. So a tool that replaces a text reads it again before the write, and refuses the edit when a field that the Approval showed is different. The pin holds the digest of the old values. Both values of the comparison come from the Platform, because a Platform can normalize a text. This costs one read for each edit. Deletes do not compare the text.

When LinkedIn can get a field of a profile form that the changes do not name, the Approval shows that field with its value. The pin holds the values of all filled fields, and the write stops when the form gives others.

The page of a Pending write shows each picture, because a URL and a size do not tell the Owner what goes out. For the same reason its push has no Approve button. The server keeps the JPEG files of the pin with the Pending write and serves them itself, below the link with the approval token. A picture from its own URL could be another file, and it would show the address of the Owner to a third party. The server deletes the files when the write ends, and after 24 hours at the latest. When it is off at that time, it deletes them at its next start. An elicitation dialog takes only text, so it shows the URL and the size.

The write downloads each picture again and compares it with the pin. This check is the same for both ways to approve, and no write depends on the kept files.

No value can pass for another part of an Approval. A title, a name or a URL is in quotes on one line. A text of another person, and the old and the new value of a field, are in quoted lines. Only the text of the write itself, at the end, has no marks. Characters that a browser shows as a line break count as one. Invisible characters and the controls that change the order of the text show as escapes, except the flags of England, Scotland and Wales, and a single joiner or emoji selector behind a visible character. A run of them is an escape, because it can encode a hidden text. The write sends the text as the Client gave it.

## Considered Options

- Dedicated agent accounts: no risk to the personal identity, but no personal feeds, inbox or network.
- A second lookup of the target after the Approval that fails when the target changed: it costs requests, and the target can still change between the lookup and the write. The pin has no such gap. The old text of an edit has no pin that a Platform accepts, so there the second read stays, with a gap of one request.
- Allowlist only, without Approval: faster for autonomous Agents, but no human check before a post goes out under the Owner's name.
