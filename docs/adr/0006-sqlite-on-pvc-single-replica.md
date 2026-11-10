# SQLite on a PVC, one replica

All state lives in one pure-Go SQLite database (`modernc.org/sqlite`) on a persistent volume, served by a StatefulSet with one replica: the client libraries' stores (device identity, cookies, tokens), Pending writes and the audit log of Write actions. The device identity must survive restarts, because a new identity looks like a new device to the Platform. One replica also keeps per-Account rate limits in one process, so no distributed limiter is needed.

The volume needs no backup. It holds the Owner's session cookies, and a copy in a backup is as sensitive as the Accounts themselves. Losing the volume costs a new device identity and a new cookie import.

## Considered Options

- Postgres: allows more replicas, but needs a custom store per library and one more database to run.
- go-reddit's `FileStore` plus JSON files: least code, but no queries over the audit log.
