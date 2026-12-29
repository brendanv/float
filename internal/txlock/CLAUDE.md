# internal/txlock

Serializes all mutations to the float data directory. Every write to journal files, config, rules, bank profiles, prices, account declarations, snapshots, or integration metadata should happen through `TxLock.Do()` or `TxLock.DoWith()` unless a caller has an explicit higher-level lock and knows why cache/snapshot behavior is not needed.

## Write Protocol

`Do(ctx, msg, fn)` / `DoWith(ctx, msg, extraPaths, fn)`:

1. Acquires an internal `sync.Mutex`.
2. Snapshots all `*.journal` files under `dataDir` into memory, plus any extra paths declared by the caller.
3. Runs caller-provided `fn` to perform the actual writes.
4. Runs `hledger check` against the configured main journal.
5. If `fn` or `hledger check` fails, restores all snapshotted files (journals and declared extras) and deletes journal files or declared-absent extra files that `fn` created during the failed write. The generation counter is bumped on failure too, since a concurrent read may have cached results computed from the intermediate (reverted) file state.
6. On success, bumps the atomic generation counter to invalidate caches.
7. If a `gitsnap.Repo` was registered with `SetSnap`, commits the successful mutation with `msg`; commit errors are logged (at Error with `slogctx.Unattended()`, so they are pushed as a notification) and are not returned.

## API

- `New(dataDir, client)` — create a lock using the data directory and hledger client.
- `Do(ctx, msg, fn)` — run a journal-only mutation under the write protocol. Equivalent to `DoWith` with no extra paths.
- `DoWith(ctx, msg, extraPaths, fn)` — run a mutation that also touches non-journal files. `extraPaths` is a list of absolute paths to files that `fn` may create, modify, or delete. These are snapshotted before `fn` runs and reverted on failure alongside the journal files.
- `DoConfig(ctx, msg, paths, fn)` — run a mutation confined to non-journal files that cannot change any hledger query result (config.toml, rules.json, templates.json, bank profile rules files, documents.json, document blobs under `documents/`). Snapshots/reverts `paths` like `DoWith`, but skips `hledger check` and does not bump the generation counter — only `fn` failing (not `ErrNoChanges`) triggers a revert. Gitsnap still commits on success. Refuses any path ending in `.journal`. Use `DoWith` instead whenever a mutation might affect a query result — when in doubt, default to `DoWith`.
- `DoWithPublish(ctx, msg, extraPaths, fn)` / `DoConfigPublish(ctx, msg, paths, fn)` — same protocols, but `fn` returns `(publish func(), err error)`. `publish` (may be nil) runs only after `fn` and (for `DoWithPublish`) `hledger check` succeed, while the mutex is still held and before the generation bump/commit hooks; it is skipped on failure and on `ErrNoChanges`. `DoWith`/`DoConfig` are thin wrappers with a nil publish.
- `Generation()` — current cache generation.
- `BumpGeneration()` — manually invalidate caches, e.g. after a snapshot restore. Also fires commit hooks with the new generation.
- `OnCommit(fn)` — register a `func(gen uint64)` hook fired after every generation-bumping success (`DoWith`/`Do` commits and `BumpGeneration`), not on failure/revert or `DoConfig` (which never bumps the generation). Hooks run synchronously in registration order right after the bump, so a hook must not block — `internal/warm` uses this to schedule a debounced cache-warming pass rather than warming inline.
- `SetSnap(repo)` — enable automatic git snapshots after successful writes.
- `WithReceipt(ctx)` — returns a context and a `*Receipt` that every successful `Do*`/`DoConfig*` under that context records its snapshot commit into. `Receipt.Undoable()` returns the snapshot only when exactly one write committed, its gitsnap commit succeeded, and every declared extra path is `gitsnap.Repo.Tracks`-ed (so a write that also changed `config.toml` is never undoable). The ledger `UndoInterceptor` uses it to put undoable snapshots in the `Float-Snapshot` response trailer.
- `WithGroup(ctx, Group{ID, Items, Message})` — writes under contexts with the same `ID` share one snapshot: while HEAD is still the group's own snapshot, the next write amends it (new hash, message from `Message(distinct items)`); once any other write has made a snapshot, the group starts a new one, as it does after a restart. Check, revert and generation bump are per write as always. The review page's writes and a price backfill run's use it. `Receipt.GroupItems()` gives the number of distinct items in the snapshot.
- `ErrNoChanges` — sentinel `fn` can return to signal it made no modifications. `DoWith`/`Do` treat this as success but skip `hledger check`, the generation bump, and the gitsnap commit. Useful for combining multiple idempotent startup migrations into one locked section without paying for a check when none of them had anything to do.

## Declaring Extra Paths

Use `DoWith` whenever `fn` writes files other than `*.journal` files. Pass the absolute paths of all non-journal files that `fn` may touch:

- `config.toml` writes: `h.configPath`
- `rules.json` writes: `rules.FilePath(h.dataDir)`
- `templates.json` writes: `templates.FilePath(h.dataDir)`
- `rules/*.rules` writes: `filepath.Join(h.dataDir, profile.RulesFile)`
- legacy `uploads/**/*.csv` removals (uploads migration): `documents.UploadsMigration.Paths()` from the pre-lock plan
- `documents.json` writes: `documents.FilePath(h.dataDir)`
- `documents/<id><ext>` writes/removals: `documents.BlobPath(h.dataDir, doc)` computed before the lock (an upload mints its ID from a pre-lock read and re-checks it inside)

Paths that do not exist before `fn` are tracked as absent: if `fn` creates them, they are removed on revert. Paths that exist before `fn` have their content recorded and are restored on revert.

## Important Boundaries

- `hledger check` is the validation gate; do not duplicate hledger accounting validation in callers.
- Revert covers files only, never memory. A callback must not publish in-memory state derived from its writes (e.g. a handler's cached config): with `Do`/`DoWith`, a later check failure reverts the files and leaves memory stale. Return a publish func from `DoWithPublish`/`DoConfigPublish` instead, so the state changes only once the write has committed and before any other writer can take the lock.
- Keep `fn` small and deterministic. Do network calls before acquiring txlock when possible, then re-check deduplication/state inside the lock before writing.
- Callers that write both journal files and non-journal files (e.g. CSV imports that also store the original file as a document) must use `DoWith` so all touched files are covered by the snapshot.
