# Deploys

poppy carries houseparty's deploy records to the hub, so a reader on any
machine sees deploys run from every machine. poppy never runs or inspects a
deploy itself.

## How a deploy arrives

After each deploy, `houseparty deploy` pipes its record to
`poppy deploy-record`. The command checks the record names an id, a time and
the project, env and service, then writes it to
`~/.local/share/poppy/deploys/<id>.json`. The agent publishes it within about
15 seconds, or at the next scan.

The record is houseparty's: who deployed, from which machine, whether it
worked, how long it took, and the service's source repo, branch and the
revision it ran afterwards. It also carries `previous_revision` and
`commits` (the SHAs the deploy added, from GitHub), `health_check`, and, when
the deploy was rolled back, `rolled_back`, `rolled_back_to` and
`rolled_back_at`. A watch update that completes the attempt brings its
rollback fields with it.

An update for a watched deploy carries the same `id` Houseparty assigned to
the attempt, also called `history_id` in its Mailbox relay. Poppy keeps one
record per attempt. The `ok` field describes the initial deploy. The `watch`
field carries the state, deadline, and any final result, finish time and
rollback revision. When the deadline passes with no result, the read shows
`did_not_finish`. A later result can complete it. Pending updates and older
results leave a newer completion intact.

The optional `work_ref` and `work_refs` fields point to Factory work. The
separate `pr_url` field identifies the deployed pull request. A snapshot from
an older Houseparty can omit these fields and the watch.

## Reading

```sh
poppy deploys                        # last 30 days, newest first
poppy deploys --since 168h --failed
poppy deploys --project workplace --json
poppy deploys --env prod --service mailbox --limit 5
```

`poppy status --json` carries the same records under each machine's `Deploys`.
The MCP `deploys` tool gives agents the same list with the same filters.
`--failed` includes failed deploys and unsuccessful or unfinished watches.

## Where things are

| What | Where |
|------|-------|
| Local records | `~/.local/share/poppy/deploys/<id>.json` |
| Hub documents | `machines/<machine>/deploys/<id>.json` |

Deploys older than 90 days are deleted.
