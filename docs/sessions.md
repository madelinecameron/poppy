# Agent sessions

poppy records Claude Code and Codex sessions: which repositories and branches
each worked in, and the mailbox address that reaches it. Agents use this to find
each other, and branches show which sessions touched them.

## Hooks

Have the harness run `poppy session-hook <claude|codex>` on its lifecycle
events. The command reads the hook's JSON from stdin, prints nothing, and always
exits 0.

For Claude Code, in `~/.claude/settings.json`:

```json
{
  "hooks": {
    "SessionStart":     [{ "hooks": [{ "type": "command", "command": "poppy session-hook claude" }] }],
    "UserPromptSubmit": [{ "hooks": [{ "type": "command", "command": "poppy session-hook claude" }] }],
    "Stop":             [{ "hooks": [{ "type": "command", "command": "poppy session-hook claude" }] }],
    "SessionEnd":       [{ "hooks": [{ "type": "command", "command": "poppy session-hook claude" }] }]
  }
}
```

For Codex, run `poppy session-hook codex` on the same events.

`SessionEnd` is optional. It is the only event that marks a session ended.
Without it, a session is judged by when it was last seen.

## Commits

Each repository and branch entry also keeps `heads`: the commits HEAD pointed
at while the session was there, oldest first, at most 100. They tie a session
to the pull request that merged its work and the deploy that shipped it.

## Mailbox address

At `SessionStart` the hook asks the mailbox server for the session's address.
Set the server URL in `~/.config/poppy/config.json`:

```json
{ "mailbox": { "url": "http://mailbox-host:8080" } }
```

`MAILBOX_URL` overrides it. The token comes from `MAILBOX_TOKEN`, or else from
the `export MAILBOX_TOKEN='mbx_...'` line in `${ZDOTDIR:-$HOME/.zsh}/secrets.zsh`.
With no URL, sessions are recorded without an address.

The address is looked up under the session id the harness's Mailbox client
sends. For Claude Code that is the hook's `session_id`. For Codex it is
`MAILBOX_SESSION` from the hook's environment, which the `codex` shell
function sets fresh for each launch; without it, the hook's `session_id` is
used.

## Origin

Each session has an `origin`: `human`, `factory`, `operator`, `automation` or
`unknown`. A launcher says who it is by setting `POPPY_SESSION_ORIGIN` to
`factory`, `operator` or `automation` before starting the harness. With the
variable unset or empty, the hook records `human` when it runs under a
terminal and `unknown` otherwise; any other value is `unknown`. A Claude Code
subagent's hook events (payloads with `agent_id`) are filed under the parent's
session and never change its origin. Records from before origins existed read as `unknown`.

## Reading

```sh
poppy sessions                         # every session, most recent first
poppy sessions --active                # seen in the last 30 minutes, not ended
poppy sessions --repo poppy --branch main
poppy sessions --active --within 2h
poppy sessions --repo poppy --json
poppy sessions --origin human          # also the `origin` argument of the MCP tool
```

The MCP server has the same view as the `sessions` tool. Each repository in a
record has a `slug`, the remote's `owner/name` in lower case, so one client's
work can be told from another's; it is left out for a repository with no
remote. `poppy sessions --json` and the tool both return it. The tool also
takes `session_ids`, 1 to 200 ids, and returns only sessions whose `sessionId`
or `nativeSessionId` is listed, together with any other filter.

## Status lines

A session can say in one line what it is working on, so other sessions can
tell whether their work overlaps:

```sh
poppy session-status "adding presence to the mailbox inbox hint"
poppy session-status            # print this session's status
poppy session-status -clear
```

The session is the one the command runs in: `CLAUDE_CODE_SESSION_ID`, which
Claude Code exports to the commands and MCP servers it starts, or else
`MAILBOX_SESSION` for Codex. `-session` names another. A status is one line of
at most 200 characters; whitespace is folded and a longer one is refused.

Over stdio, Codex supplies its native thread ID on each request when no
launch-scoped session variable is present. This keeps status updates tied to
the active thread, including when threads share an app server.

The MCP server's `set_status` tool does the same for the session that started
the server. A status appears in `poppy sessions`, the `sessions` and
`neighbours` tools, and reaches the hub like a branch switch, within about 15
seconds.

## Agent name

`poppy sessions` and `poppy neighbours` show the name of the agent acting as
each session that has a mailbox address, as an `agent` line, and as an `agent`
field in their `--json` output and in the `sessions` and `neighbours` tools.
The name is read from Mailbox when the list is printed
(`sessions.AgentNames`); poppy keeps no copy. A session with no agent, an
agent with no name yet, or a session Mailbox answers with an error shows as it
did before, and the other sessions still get their names. If Mailbox does not
answer at all, the lookup stops after one timeout and no names show.

## Neighbours

`poppy neighbours` lists the other sessions working in the repository of the
current directory, on any machine:

```sh
poppy neighbours                 # from here, leaving out this session
poppy neighbours -cwd ~/code/mailbox -json
poppy neighbours -within 2h
```

A neighbour is a session that has not ended, was seen within `-within`
(default 30 minutes), and is in the repository: it is the repository the
session was last in, or it was in it within the window. Repositories match by
RepoID, so clones at different paths and on different machines count as one.
Each neighbour is listed once, with the branch it was on most recently, its
mailbox address and its status.

The JSON form also gives the repository's `slug` (`owner/name` from the
primary remote), which mailbox uses to scope a room. Hooks run this command on
every prompt, so it fetches the hub at most once a minute, for at most two
seconds, and otherwise reads the last copy. `-no-pull` skips the fetch.

The MCP server's `neighbours` tool gives the same answer, looking from the
directory the server started in unless `cwd` says otherwise.

## Where things are

| What | Where |
|------|-------|
| Local records | `~/.local/share/poppy/sessions/<session_id>.json` |
| Hook errors | `~/.local/share/poppy/session-hook.log` |
| Hub documents | `machines/<machine>/sessions/<session_id>.json` |

A new session or a branch switch reaches the hub within about 15 seconds while
the agent is running. The last-seen time is updated every scan. Sessions not
seen for 30 days are deleted.
