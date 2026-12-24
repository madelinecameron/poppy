# Hub integrity check

Each scan also checks the shared state repository itself, on the machine that
holds it. The result appears in `poppy status` and in every machine's report.

Git can keep running on a damaged repository. A restart in the middle of a push
can leave zero-length object files behind. Git warns once, skips the bad pack,
and every command still succeeds, so a check that only asks git sees nothing
wrong. poppy runs two checks against the files directly:

- a search for zero-length files under `objects/`
- `git fsck --full --strict`, for damage that leaves a file non-empty

```sh
poppy hub-check                      # check the hub this machine publishes to
poppy hub-check --json
poppy hub-check --no-fsck            # zero-length search only
poppy hub-check --local --repo PATH  # check a repository on this machine
```

## Preventing the damage

By default git does not flush loose objects to disk, and a small push arrives
as loose objects. Turn the flush on in the hub:

```sh
git -C ~/poppy-hub.git config core.fsync all
```

poppy sets this itself in its local copy of the hub and in the snapshot
mirrors it creates.

## Results

The result is `clean` only when both checks ran and found nothing. If a check
could not run (host unreachable, nothing configured, check turned off, output
cut short), poppy reports `NOT CHECKED` with the reason instead of `clean`.

`poppy hub-check` exits non-zero for any result other than `clean`.

## Fleet verdict

`poppy status` and the MCP `fleet_status` tool combine every machine's last
check into one verdict:

- A report counts only while it is current. The machine's heartbeat and the
  check itself must both be newer than `staleAfterSeconds` (default one
  hour, twelve scan intervals). Older reports are listed as `stale` and
  counted as silent. They do not affect the verdict.
- Current checks are grouped by host and repository. Only the newest check in
  each group counts. Older ones are marked `superseded`.
- The verdict is `found` if the newest check of any repository found damage,
  and `clean` if at least one current check ran and none found damage.
- If no current check ran, the verdict says why, and is never `clean`.

## Access

The check runs shell commands on the hub machine, so it cannot use the account
in `hubRemote` if that account's shell is `git-shell`. It connects with
`hubCheck.host`, or `snapshot.mirror.host` if that is unset, and takes the
repository path from `hubRemote`. A `~/` there means the home of the user
`hubRemote` names, or of the connecting account when it names none. It only
reads. If no host is set, the check reports itself as not configured.

When poppy runs on the hub machine itself, both checks run locally without
ssh.

## Cost

A full `git fsck --strict` of a 136 MB hub takes about 16 seconds, and of a
2.6 GB hub over three minutes. It runs every cycle by default. Set
`hubCheck.fsckIntervalSeconds` to run it less often. A cycle that skips the
fsck is reported as not clean. A restart of the hub machine since the last
check, or a previous fsck that found damage or did not finish, always triggers
a full fsck.

## Time limits

Two settings bound one check, in seconds:

| Setting | Bounds | Default |
| --- | --- | --- |
| `hubCheck.fullTimeoutSeconds` | a check that runs the fsck, including one forced by a restart | 600 |
| `hubCheck.timeoutSeconds` | a check that runs the zero-length search alone | 120 |

A value of zero or less uses the default, and anything over 86400 (one day) is
treated as 86400. The search-alone bound is never longer than the full one.
The ssh connection itself still gives up after 10 seconds.

The hub machine stops its own `git fsck` shortly before the full bound
(600 seconds leaves the fsck 580), so it does not keep running after poppy
gives up, and the next check never overlaps it. A check that hits either
bound is reported as `NOT CHECKED` with a reason saying it was stopped, and
`"timedOut": true` in `poppy hub-check --json`. That is different from a
failed connection, whose reason carries the ssh error. Zero-length files the
search found before the time ran out are still reported as `found`. The next
cycle runs the fsck again.

The check runs before the cycle publishes, so a slow fsck delays that cycle's
publish by up to the full bound.

### Choosing values for a large hub

Time one fsck on the hub machine, with the hub's path:

```sh
time git --git-dir=/path/to/hub.git fsck --full --strict
```

Set `hubCheck.fullTimeoutSeconds` to about twice that, and at least 30 seconds
more. If the fsck takes a large share of `scanIntervalSeconds`, also set
`hubCheck.fsckIntervalSeconds` (for example 21600 for every six hours) so most
cycles run only the zero-length search:

```json
"hubCheck": {
  "enabled": true,
  "fullTimeoutSeconds": 900,
  "fsckIntervalSeconds": 21600
}
```

To go back to the defaults, delete `fullTimeoutSeconds` (and
`fsckIntervalSeconds`) from `hubCheck` in the config file. `poppy scan` and
`poppy hub-check` read the file each run; the daemon reads it when it starts,
so restart the daemon after the edit.

### Reading a scan's result

A cycle reports publication and the hub check separately. `poppy scan`
prints `published to hub` or `hub unreachable; queued locally` for the
publish, then a `HUB` block for the check. The daemon logs `scan complete`
with `hub=<verdict>` and `pushed=true` when the publish worked, and
`published locally, hub unreachable` when it did not. A scan can publish
successfully while the check reports `failed` because it timed out; the
`hub` field and the check's reason say which.
