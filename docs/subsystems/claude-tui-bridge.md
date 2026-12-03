# Claude TUI bridge: a Claude account answered by the interactive Claude Code

A Claude subscription account set to `tui` is answered by the genuine
interactive Claude Code, run in a private tmux on this machine, instead
of the [standard bridge](claude-subscription-bridge.md) to Claude Code's
stream-json. Its provider, model IDs, routing and allowance are the same
either way. Linux only, and off by default: every account is `standard`
until it is set otherwise.

The bridge is a port of
[claude-tui-boost](https://github.com/Guuuu233/claude-tui-boost) v0.2.16
(`f57ee457cf7f41ecc18ed8284519ab565f46ad16`, MIT), itself a fork of this
repository's standard bridge. The Go runtime lives in
`internal/gateway/claude_tui_runtime_*.go`; `internal/claudetui` carries
the embedded wrapper and its licences. Its licences are
kept: `internal/claudetui/LICENSE.claude-tui-boost`, and the wrapper's
`internal/claudetui/wrapper/LICENSE` (desplega.sh, MIT) with
`wrapper/ADAPTATIONS.md`. Not taken: the plugin's precompiled runtime and
helper binaries, its HTTP runtime (bridge-auth-v1 HMAC, nonce cache,
managed key, supervisor), its legacy-migration certificates, its WSL
path, and the `claude -p` start path (`subscriptionBridge.start`): a TUI
account is never answered by `claude -p`.

## Which accounts, and when

- `accountClaudeModes` on the Claude provider in `providers.json`, by
  account name in lower case, holds the accounts set to `tui`
  (`provider.ClaudeModeOf`, `normalAccountClaudeModes`; `standard` is the
  absence of an entry). It is copied, cloned and moved with an account's
  rename as `accountConcurrency` is.
- It is set with `magpie claude-code mode <account> [standard|tui]` or
  `POST /api/providers/claude-mode` `{id, account, mode}`
  (`provider.SetAccountClaudeMode`), and from the account row's mode pill
  in the window. Refused: an unknown account, a mode other than the two,
  a provider that isn't the Claude subscription, `tui` on a platform
  other than Linux (`provider.ClaudeTUIGOOS`), and the account Claude
  Code itself is signed in to in the user's home (`claudeOwnOnly`): run
  in a folder of magpie's, it would share that home's refresh token.
- The gateway reads the modes once, when it starts serving
  (`gateway.tuiModes`, `ClaudeTUILive`); a change takes effect at its next
  start. It writes what it read to `<config>/claude-tui/live.json` with its
  pid (`writeTUILive`), which the CLI and the providers' state
  (`claudeTuiNow`, `claudeTuiLive`) read to show the mode in effect beside
  the one set.

## Runtime path

`serveClaudeSubscription` hands an account set to `tui` to
`serveClaudeTUI` (`internal/gateway/claude_tui.go`), after its
`bridgeTurn` accounting, so a restart to update waits for TUI turns too.

1. `setUpClaudeTUI` (once per process, also run as the gateway starts
   serving when an account is set to `tui`): `tuiRuntimeSupported`
   (Linux), `claudebridge.LoadMCPConfig`, `initTUIRuntime` with the
   gateway's own (below), `tuiRuntimeCheck` for tmux ≥ 3.2, Claude Code ≥
   2.1.268 and Bun, `tuiRuntimeInstallWrapper`, `tuiRuntimeSweep`. What
   is missing is logged, and every TUI request answers 502 with it. Nothing
   is installed, downloaded or run with sudo.
2. A client cache-mark opt-in (`X-Magpie-Cache-Marks: client`) is refused
   400: the run's cache slots are Claude Code's own. The short system
   prompt setting (`claudeLeanPrompt`) applies as on the standard bridge
   ([below](#the-callers-instructions-as-the-system-prompt-claudeleanprompt)).
3. The account's config folder (`tuiAccountDir`): its saved sign-in's,
   `provider` `claude-accounts/<hash>`, refreshed by magpie as for the
   standard bridge. Claude Code's own home is never run in or copied.
4. The request is parsed in its client's API (`parse`); a Messages
   request goes on as it came, the others as `buildAnthropic` renders them,
   without the stand-in tools it declares for a history's calls when none
   are offered (`tuiMessages`).
5. `tuiRuntimeBridge.Serve` with the owner `tuiRuntimeOwner(id, user,
   MCP server name)` (part of every checkpoint's identity) and the
   conversation from the request's session header (`sessionOf`;
   none: the request runs stateless). Its `serveLite` and
   `serveMessagesInner` answer through a responder: the gateway's
   (`tuiResponder`) writes refusals in the client's protocol and relays the
   events through the gateway's own `relay`, which counts the
   usage and says the account's allowance (`limitHeaders`). Native failures
   are classified before being emitted as shared events;
   an account usage limit is a 429 (`tuiRuntimeErrorStatus`).
6. A failure is answered as a failure: a TUI account is never answered by
   the standard bridge in its place. Routing goes on to a group's next
   member as for any failed try.

The runtime uses the gateway's `Request`, `Message`, `Part`, `Tool`,
`Event`, `Usage`, Claude CLI usage and allowance types, MCP tools and
results, Anthropic codec, bounded body reader and response relay directly.
Protocol changes are owned by the gateway implementation; the TUI keeps only its
native-session, checkpoint, recovery and terminal-process state.

TUI-only request state lives in `tuiRuntimeRequest`
(`internal/gateway/claude_tui_runtime_request.go`), not the gateway's
`Request`. It embeds the shared request by value, preserving the existing
copy-before-transform behavior for compaction, history seeding and resumed
branches. Replay fingerprints and injected search-tool names stay in this
wrapper too. Parsing still delegates to the shared Anthropic codec; shared
gateway helpers receive the embedded request. No protocol fields or codec
implementations are copied into the TUI wrapper.

The UI's additional script allowance is kept in
`internal/gui/claude_tui_budget_test.go`. The upstream budget constants and
their history remain unchanged; only the test's effective thresholds add
the TUI allowance. This keeps recurring upstream budget updates separate
from the fork's per-account mode control.

## What the bridge is given (`tuiRuntimeConfig`)

| Field | From the gateway |
| --- | --- |
| `ClaudePath` | `claudecode.Find` (this machine's, else magpie's download; never WSL) |
| `Wrapper` | the absolute Bun and the installed bundle |
| `Tmux` | the tmux `tuiRuntimeCheck` found |
| `HelperArgv` | magpie's own executable, `claude-mcp-helper` |
| `MCPServer` | `claudebridge.MCPServerName()` |
| `CallbackBase`, `AddCallback`, `DropCallback` | `tuiRuntimeCallbackBaseURL`, and `lanGuard`'s `ownCallback` tokens |
| `Room`, `Leave` | `claudeRoom.takeStarting` (its `up` said at the wrapper's first line), `claudeRoom.leave` |
| `Env` | the account's proxy (`netproxy.EnvForBunWith`), `CLAUDE_CONFIG_DIR`, `IS_SANDBOX` as root |
| `MaxRSS` | `claudeTuiMaxRSSMiB`, else `claudeRunBudget` |
| `CanSearch`, `SearchHandler`, `NoteLimits`, `MovedOff` | the gateway's search availability and web search, `provider.NoteClaudeLimits`, `provider.ClaudeCodeMovedOff` |
| `LeanPrompt` | `settings.ClaudeLeanPrompt`, read for each request |
| `IdleTTL` | `settings.ClaudeTuiIdleSeconds` as a duration, read per turn (unset: 60s, 0: none) |
| `Nudge` | `claudeRoom.nudge`: a process that came to wait idle can be let go for room |

## The MCP server name and tool names

`MAGPIE_CLAUDE_MCP_NAME` names the server on both bridges: the
`--mcp-config` key (`tuiRuntimeInteractiveMCPConfig`), the helper's
`serverInfo.name`, the tool prefix read back from the transcript and from
callbacks, the image tool the run is told to call, the calls written into
a rebuilt session (`tuiRuntimeWriteClaudeTranscript`), the calls in a text prompt
(`tuiRuntimeRenderParts`), and the hooks' filter (`CLAUDE_BRIDGE_MCP_SERVER`, set by
the bridge for the wrapper). Tool names go through the same encoding as
the standard bridge's, `claudebridge.ToolName`, and come back as declared
(`tuiRuntimeSubscriptionRun.declaredLocked`). The name is part of the owner, so a
conversation's checkpoint is not taken up under another name: its next
turn is rebuilt from the request.

An offered client tool named without its MCP prefix is repaired rather than
ending the request (Grok's first turn after compact, a reported deployment 10-28).
`readInteractiveOneTurn` keeps the call's ID and arguments. At the tool
round's boundary, `keepToolRepair` retains its native transcript through
that round, normalizing only the tool names in a copy, and reaps the old
process before delivering the buffered calls. Native unknown-tool results
and anything generated after them are not carried over. Unoffered tools,
invalid IDs and read-only recovery keep their existing refusal behavior.

This is a pending tool round, not a successful checkpoint or a live MCP
waiter. `takeToolRepair` finds it by the returned call IDs, including for a
stateless client, using the existing ownership, context, history and result
set checks. The copied transcript receives the real results and
`liteResultsReceived`, as a parked run's copy does (`liteParkedBranch`), and
is resumed with the turn typed in (`tuiRuntimeRepairPrompt`): what the user
said with the results, or `liteContinueText` when they came alone. A typed
prompt waits for the MCP tools to be listed (`waitForMcpListed`). The copy was
resumed with `--reply-on-resume` before: Claude Code sends that first
request itself as soon as its input box is up, before the interactive TUI
has listed its MCP tools, so it went out with `tools: []` (2.1.304 and
2.1.308; a reported deployment 10-29: 28 tools became 0, a cache write, and a one-line
answer that ended the turn). `MCP_CONNECTION_NONBLOCKING=false` didn't
change that. Normal calls still use their live MCP waiters. Only a complete
delivered answer saves a new checkpoint.

The pending copy is held in memory for the existing five-minute tool wait;
a stateless run retains its cwd slot until the continuation ends or the
copy expires. Shutdown releases it too. After expiration or a restart,
the caller's complete history can rebuild a session through the ordinary
fallback instead. The original transcript is not edited. The prefix before
the corrected call is retained, but cache reuse from the changed tool name
onwards is not guaranteed. Tests: `TestClaudeTUIRuntimeBareToolRound`,
`TestClaudeTUIRuntimeBareToolMustBeOffered`,
`TestClaudeTUIRuntimeBareToolResumesWithTheTurnTyped` and
`TestClaudeTUIRuntimeRealBareTool`, whose continuation must be asked with
the run's tools.

The runtime reads the gateway's shared search-in-progress context.
A TUI run used as the search provider enables native `WebSearch`; an ordinary
run uses the gateway's private MCP search when `CanSearch` says one is
available, and native search otherwise. Native search calls stay inside Claude
Code; the wrapper preserves their `tool_use_result` query and hits for the
client's search events. This keeps a search-provider request from delegating
back to the gateway recursively.

Thinking blocks retain their signatures and boundaries (`KThinkStart`,
`KThink`, `KSig`) through transcript decoding and the shared gateway event
type, including signed blocks with empty text. Rebuilt native transcripts
preserve signed assistant thinking and opaque Anthropic `redacted_thinking`
blocks too (`tuiRuntimeAppendClaudeTranscript`). Messages clients can return
those blocks unchanged to an Anthropic provider.

## Safeguards size limit

Interactive runs pass safeguards through `CLAUDE_CODE_EXTRA_BODY` in the
process environment. The serialized extra-body JSON is limited to 64 KiB,
measured in bytes, not characters. Larger bodies are unsupported and rejected
with the actual size and limit before starting the wrapper or Claude. The
same guard covers first turns, history rebuilds, persisted resumes and live
safeguards updates. Safeguards are never truncated or silently omitted.

There is no Node launcher, preload, file-to-environment workaround or outbound
request rewriting layer. Settings-file and runtime environment injection can
avoid the initial exec limit but still break Claude's child-process launches.
Claude continues to construct and send its own upstream requests.

## The wrapper

`internal/claudetui/wrapper/src` is claude-bridge as claude-tui-boost
adapted it, with magpie's changes (see `ADAPTATIONS.md`). It is built with
its locked dependency (`zod` 4.6.6, `bun.lock`) into
`wrapper/dist/claude-bridge.js`, embedded (`tuiRuntimeWrapperBundle`) and written by
`tuiRuntimeInstallWrapper` to `<config>/claude-tui/wrapper/<content hash>/`, 0600,
whole or not at all. Rebuild it after a change to `wrapper/src`:

```sh
cd internal/claudetui/wrapper
$BUN install --ignore-scripts --frozen-lockfile
$BUN build ./src/cli.ts --target=bun --outfile=dist/claude-bridge.js
$BUN test
```

It runs on the Bun `plugin.BunPath` gives: `$MAGPIE_BUN` (1.1.0 or newer)
or the one magpie keeps for plugins, under its `magpie-bun` name or the
name it was downloaded under before, which is not renamed. It never
downloads one. Hooks run that Bun by its absolute path (`process.execPath`
in `buildInternalHookCommand`), so no `bun` on PATH is needed. Every hook
is written to the run's own `.claude/settings.local.json`; the user's
`~/.claude/settings.json` is never written (the wrapper's install and
uninstall flags are left out). `--fork-session` is refused: the wrapper
tails the session it resumes, and the gateway forks a session by copying
its transcript (`tuiRuntimeForkTranscript`). The trust record goes to the account's
`.claude.json` (`CLAUDE_CONFIG_DIR`); under magpie the wrapper refuses to
start without one. A JSON Schema is passed in a file (one argument holds
128 KiB on Linux) and checked within bounds: schema 256 KiB, reply 4 MiB,
depth 64, 10,000 items in one list or object, 100,000 values, 8 issues
said (`JSON_LIMITS`). A root run uses permission bypass only when its
own environment supplies `IS_SANDBOX=1` or `CLAUDE_CODE_BUBBLEWRAP`; the
gateway supplies the former for root, as on the standard bridge. The same
choice controls both the launch flag and work-directory settings.

## Processes, room and memory

- Each run's wrapper starts its own tmux server in the foreground
  (`tmux -S <socket> -f /dev/null -D`), on a socket in
  `<tmp>/magpie-claude-tui-<uid>/<gateway pid>-<token>.sock`: never the
  user's tmux. The wrapper ends it with `kill-server`; the gateway ends it
  again by its socket once the wrapper is reaped (`tuiRuntimeKillTmux`).
- A run takes one place in `claudeRoom` before its wrapper starts and frees
  it once, after the whole tree has ended (the goroutine after
  `tree.Wait` in `startInteractiveWithPromptImages`). A place is held while
  the run waits on tool calls. A run that finds no room is answered 503
  (`tuiRuntimeRoomError`), as the standard bridge's is. The place counts as
  starting until the wrapper's first line (`tuiRuntimeUpOnOutput`:
  `bridge_ready`, or the turn's `system/init`), so no more Claude Code start
  at once than `claudeStartsMost`, and a new one waits for memory left
  ([claudeRoom](claude-subscription-bridge.md#how-many-claude-code-processes-run-clauderoom-2956)).
  `TestClaudeTUIRunIsUpAtItsFirstLine`.
- Abort/finish fences native startup before removing the run. A run closed
  while waiting for room cannot launch later. An already-admitted process
  start publishes its tree and completion signal before teardown inspects
  it, without holding a run lock across process startup or the room wait
  (`beginNativeStart`, `fenceNativeStart`). A refused startup gives back its
  room once. `TestClaudeTUIRuntimeClosedStartupCannotLaunch` covers shutdown
  while waiting; `TestClaudeTUIRuntimeNativeStartFenceWaitsForPublication`
  covers an admitted start racing teardown.
- `tuiRuntimeProcTree` notes the processes under the wrapper, each by its start
  time (tmux gives a pane a session of its own, so they aren't in the
  wrapper's group), every `tuiRuntimeRssEvery` (2s) and as the run is ended. Their
  resident memory together past `MaxRSS` ends the run with an error naming
  `claudeTuiMaxRSSMiB`; a reading that fails ends nothing. It is a
  reading, not a limit: systemd's `MemoryHigh`/`MemoryMax` are the hard
  ones, if wanted. The wrapper is given `oom_score_adj` 500 as it starts,
  which what it starts inherits, and `look` gives it to each descendant it
  first sees (`claudeOOMAdjust`): the kernel ends a run before the gateway.
  `TestClaudeTUITreeIsFirstForTheOOMKiller`.
- Ending a run (`abort`): SIGINT to the wrapper, whose teardown ends its
  tmux; after `tuiRuntimeInteractiveAbortGrace` (5s), the group and every process
  noted under it are killed, by pid and start time, never by name. The
  wrapper gets SIGTERM if the gateway dies (`Pdeathsig`). A gateway coming
  up ends the tmux servers of gateways no longer running, by their
  sockets, and removes those runs' temp folders
  (`magpie-claude-pty-<gateway pid>-*`, their callback and tools files)
  (`tuiRuntimeSweep`).
- `MAGPIE_CLAUDE_IDLE_MAX` and `MAGPIE_CLAUDE_IDLE_TTL` are the standard
  bridge's idle pool alone: a TUI run has its own idle wait
  ([below](#a-process-kept-for-the-next-turn)).
- Between a tool-use reply and its results, `tuiRuntimeBridge.Parked` contributes to
  `tuiRuntimeServer.Busy().Tools`. An attached HTTP response stays in request/bridge
  accounting instead; keep-awake and idle restart consumers see the waiting
  tool chain without counting it twice.
- Stateless cwd slots are `<tmp>/magpie-claude-stateless-<uid>-<slot>`.
  `tuiRuntimeOwnedWorkDir` rejects symlinks, directories owned by another user, and
  directories writable by others before its write probe. The same check
  protects conversation and tmux directories. Older stateless paths are left
  in place and are no longer selected.

## Turns, recovery and its limits

Kept from the plugin (`claude_tui_runtime_claude_lite.go`): tool results
go on in the live run that shows their calls, else in the parked session
copied up to the calls (`liteParkedBranch`, its runs found by call id), else
in a copy of the session of a run that went past their round (below), else
from a cut point (below), else from the conversation's checkpoint
(`restoreInteractiveSession`), else in a session rebuilt from the request's
history (`tuiRuntimeLiteSeed`), with its tools. Tool results that don't
answer the visible reply's calls are refused 409. The very same tool-result
request after its reply is answered with that reply, with no new run
(`liteCompletedToolTurn`). A run parked on tool calls is let go after 5
minutes (`tuiRuntimeInteractiveParkLongest`), a run ends after 12 hours
(`tuiRuntimeInteractiveActiveLongest`).

Completed tool replies and the replay digest include the effective caller
scope explicitly, not only the account and outer session header. Two keys
sharing that header cannot replay or replace each other's completion
(`TestClaudeTUIRuntimeCompletedReplyIsCallerScoped`). These completions are
in memory only; a restart discards them rather than migrating older entries.

Requests of one conversation run side by side, each in its own native
session. Only the very same request (its replay key: a client's retry)
waits for the one in flight, 60s, then 503 with `Retry-After: 5`
(`enterLiteTurn`); it is never answered by two native runs at once. A new
request stops a run only when it shows the conversation went on without
it (`letGoAbandonedRuns`): a run started for this same request whose client
left, or a run parked on calls the request's history holds but does not
answer. A run parked on calls of another branch is left for that branch's
results.

Identified requests acquire this gate before the completed-reply lookup
and live MCP matching. A queued identical tool-result retry therefore sees
the answer saved by its predecessor before it can start another inference
(`TestClaudeTUIRuntimeQueuedRetryRechecksCompletedReply`). Distinct requests
still branch independently; requests without an outer identity are not
deduplicated merely because their content happens to match.

### A round the run went past

A request can go on from a tool round of a run that has since made more
calls: the client kept the round's calls and results, then something else
came. Codex does this when the user steers mid-turn: it drops the call the
run went on to make, and sends the round's results with what the user said.
Grok does it after a Ctrl-C and a new ask: it keeps the round and drops the
reply that was cut off. `noteLiteParked` keeps each round a scoped run parked
on, with or without a session header, by its calls' ids, in `liteRounds`,
for `tuiRuntimeClaudeCacheTTL` (an hour) from
when it was made, whatever the run does after; a run keeps the keys of the
histories it was told (`heard`, `toldKeys`, the latest 256). `liteEarlierRound`
copies the run's session up to the round's calls, appends the results and
`liteResultsReceived` (`tuiRuntimeLiteBranchTranscript`), and resumes the
copy with what came after them (`liteContinueText` when nothing did). The
run is left as it is: its own calls may still be answered.

It does so only when the results answer every call of the round; the run
was told this very history up to them (`wasTold`: the round's reply and
its calls included, budget notices aside as `follows` allows); its owner,
scope (`tuiRuntimePrefixScope`: account and gateway key), model and
context (`interactiveEquivalentContext`) are the request's, in
the request's mode (lean or not: a new turn after the setting changed is
rebuilt); the run no longer waits on those calls (that is
`liteParkedBranch`'s case); and the session's reply that made them made
no other call (a held tool's included). Otherwise the turn goes on as
before: a cut point, the checkpoint or a rebuild. On a reported deployment (10-28) a
steer rebuilt a 44k conversation, writing 22k of it to the cache again; on
a 280k one a rebuild writes nearly all of it. On 10-29 a Grok request with
no session header, after a Ctrl-C, wrote 104k of a 126k conversation
again: these paths were tried only with a header then. `liteParkedBranch`
and `takeToolRepair` take up a run's session only in its own scope too
(`TestClaudeTUIRuntimeLiteBranchesStayInTheirScope`).

### Native checkpoints (strict prefix, no session header)

A native checkpoint (`claude_tui_runtime_native_checkpoint.go`) is where a
native transcript holds a complete reply, keyed by the **strict content
prefix** the client sent up to and including that reply, within an
isolation scope (`tuiRuntimePrefixScope(owner, caller key)`) — never by an
external session header. `ended` records one (`saveNativeCheckpoint`) for
every delivered complete reply, including a tool-use reply, of a scoped
conversation, with or without a session header: the strict prefix of the
request's messages plus the reply exactly as the client was told it
(`tuiRuntimeReplyRecorder`; for a Messages
client, the blocks `renderAnthropic` lays it out in, which are the
stream's, read back by the request parser, so a search's two blocks and
each line citing a page found are parts of their own, as in the client's
next request: `TestClaudeTUIRuntimeReplyRecorderKeepsMessagesBlocks`;
another API's client is recorded as before), the native session,
the uuid of the reply's last transcript row, the session's cwd, the model,
the instruction key and the tool-definitions hash. They live in
`<config>/claude-tui/claude-native-checkpoints.json` (24 hours, 256 per
scope, 4096 in all, oldest first); a store that doesn't read is not resumed
from and not written over. A save holds the store's lock across its write
and sync; a read never takes it, since the file is replaced by rename
(`TestClaudeTUIRuntimeNativeCheckpointFindSkipsSaveLock`). The native Claude
Code of a scoped request never compacts by itself, header or not
(`DISABLE_AUTO_COMPACT=1`, and `idleCompaction: false` in the run's
settings): a compaction would make its session a summary, not the prefix
its checkpoint names (`TestClaudeTUIRuntimeInteractiveNoHeaderConversationIsCompactionOwner`).

A conversation with no session header has a stable cwd of its own from its
first turn on (`tuiRuntimeNativeRootKey`: the scope plus the digest of its
first message), instead of borrowing a shared stateless slot whose
transcript is wiped. Because the cwd is part of the cached system prompt,
deriving it from the conversation's root — not from anything that changes
as the conversation grows — keeps it identical on every turn, so the
cached prefix holds. A compacted or edited history has a new first message
and so a new root, as intended.

A request goes on from the deepest checkpoint its history extends
(`startLiteAtNativeCheckpoint`, tried after the idle process and before any
rebuild): for each prefix ending at an assistant reply, deepest first, the
checkpoint under that exact prefix in the request's scope. The suffix after
it must be new user input only, or the complete, non-duplicated results of
that reply's tool calls, optionally followed by new input. A tool boundary
cannot be continued without all of its results. Tool results are appended to
a copy cut at the native tool round, followed by `liteResultsReceived`, and
only the new input is typed in (`liteContinueText` if there is none). The
original MCP waiter is not consumed by this copy. A non-tool turn resumes
that session in place when no run writes it and the transcript still ends
at the checkpoint's row, else forks it there. Changed instructions rebuild.
Only then is Anthropic sent the prefix it has cached; a request whose history matches no checkpoint is
rebuilt from the request. This is what lets consecutive requests without a
session header resume rather than rebuild (the a reported deployment case). Tests:
`TestClaudeTUIRuntimeNativeCheckpointResume` (a cp-wrapper transcript, told
apart from a rebuild by the first reply's row uuid) and the real
`TestClaudeTUIRuntimeRealServe/no_header_after_the_TTL`.

An in-place resume reserves the native session before inspecting its live
writer (`claimSession`); that reservation lasts through launch/publication.
A still-reaping writer remains an owner. A complete delivered writer is
aborted and reaped before its session is reused; another active writer
forces a fork. Reservation release is single-use so a delayed duplicate
release cannot remove a later start's ownership. Tests:
`TestClaudeTUIRuntimeSessionReservationPrecedesWriterInspection` and
`TestClaudeTUIRuntimeSessionReservationReleaseIsSingleUse`.

### Claude Code activity summaries

Claude Code asks for background activity text by appending its literal
"Describe your most recent action in 3-5 words" instruction to a copy of
the worker's history, including its latest tool results. The reply is not
added to the worker's conversation. `tuiRuntimeActivitySummary` recognizes
that current user-text suffix, not quotes in tool output, an earlier turn,
or a one-off request without a worker reply. A request explicitly requiring
a tool is not reclassified as an activity summary.

`serveLite` isolates this request from the worker's outer checkpoint and
live MCP handoffs, and holds its MCP tools with `tool_choice: none` while
retaining their definitions. It always forks a matching native checkpoint,
including a delivered tool boundary; it never takes the worker's idle
process or repair claim, aborts its waiter, or replaces its outer checkpoint.
The fork ends with its reply rather than entering the idle pool. Its account,
caller scope, model and instruction checks are the ordinary checkpoint
checks. When the history has no matching boundary it still rebuilds from
the supplied history; it is not truncated or replaced with a canned summary.

Previously only terminal text replies made durable boundaries. Activity
requests during a tool chain therefore missed the checkpoint and repeatedly
rebuilt the entire history (a reported deployment 11-01: 21 short activity replies wrote
4.83M tokens). Existing terminal checkpoints remain valid; tool boundaries
are recorded as subsequent replies are delivered, with no store migration.
Their `tool:` key namespace is ignored by older runtimes, which cannot
mistake an unanswered tool round for a terminal checkpoint after a downgrade.
Tests: `TestClaudeTUIRuntimeToolReplyKeepsNativeCheckpoint`,
`TestClaudeTUIRuntimeActivitySummaryForksWithoutTouchingWorker`,
`TestClaudeTUIRuntimeToolCheckpointRequiresTheExactCompleteResultSet`, and
`TestClaudeTUIRuntimeRealActivitySummary` (real CLI against a local stand-in,
comparing upstream messages, system and tools, not live cache hits).

### Held tools (a turn that may call none)

A request offering no tools that goes on from a session that had them
(Codex's own compaction request carries none: openai/codex#37305) is run
with that session's MCP definitions byte for byte, held: tool definitions
are the head of the prefix Anthropic cached, so dropping them wrote the
whole conversation to the cache again (a reported deployment 10-27: cache_read 0 and
1249, ~130k written, on both compactions). A checkpoint records the hash of
its run's definitions (`keepInteractiveTools`, kept by hash in
`<config>/claude-tui/claude-interactive-tools/`; unused for 24 hours they
go), and a resumed no-tools turn loads them (`heldTools`). The turn is
told no tools are available (`tuiRuntimeHeldToolsConstraint`); a call of a
held tool is answered as not executed by `mcpCall` and its transcript row
is never shown to the client. A turn with images is not held.

A request that sends tools but whose `tool_choice` rules some or all of
them out is held the same way (`tuiRuntimeInteractiveDefinedTools`,
`tuiRuntimeToolChoiceHeld`): its run defines every tool it was sent, byte
for byte as a turn offering them would, and offers only those
`tool_choice` lets it call (`offerLocked`); the rest are held, and a
`none` turn is told no tools are available. Grok asks for its session
title with the conversation's tools and `tool_choice: none`; with the
definitions dropped, each title wrote the whole conversation to the cache
again (a reported deployment 10-29: three titles, ~667k written, checkpoints with no
tools hash). Such a turn isn't typed into an idle process that offers the
tools (`claimHot` compares the offered set), and its own process is not
reused (`held`). Test: `TestClaudeTUIRuntimeNativeCheckpointToolChoiceHoldsTools`.

### The outer conversation's checkpoint

The conversation's checkpoint (below) is still written and read for a
session with a header when no native checkpoint is deeper. A point's
session resumed in place makes that checkpoint dirty only when it names
the same session. Checkpoints live in
`<config>/claude-tui/claude-interactive-sessions.json`; one that doesn't
read is refused, never taken for none, and those not used for 24 hours go.
The safeguards beta is resolved before matching a live run, so unchanged
safeguards continue the same tool call.

A saved account's sessions and checkpoints expire after 24 hours without
activity (`claudeAccountSessionTTL`). The gateway sweeps at startup and every
hour (`keepClaudeAccountSessions`), and an expired checkpoint is never offered
for resume even before its sweep. The next request rebuilds from the client's
history. The sweep removes the transcript, its per-session and subagent
folders, `sessions` and `session-env` entries, Claude Code's per-session temp
files, the native work directory, old paste-cache entries, held tool
definitions, and expired durable tool-journal calls (each call's registration
and result removed together). Only magpie's `claude-accounts/<hash>` directories and native
work directories are covered, never the user's own `~/.claude`. Live runs,
shelved sessions, native resume claims, and sessions named by a fresh
checkpoint are protected. Physical deletion uses the files' last write times;
an unreadable checkpoint store defers the whole pass rather than being treated
as no sessions.

Checkpoint format version 2 stores `instruction_key`, the fingerprint of
the rendered external system instructions, instead of the old catch-all
`context_key`. Version 1 is not accepted or
migrated: stop the service, back up and move aside
`claude-interactive-sessions.json`, then start the new binary. Keep the native
transcripts. Existing conversations rebuild from their next request once and
save version 2 checkpoints. For rollback, restore the old binary and its
checkpoint backup together. An incompatible file left in place is an error,
not an empty store, and writes never silently replace it.

A resume marks its checkpoint dirty before it starts. When it ends with no
answer and no tool call (its client went away, its start failed), the run,
once reaped, takes it back (`rewindCancelledResume`): the session's
transcript is cut to its length at the start, if it still begins with the
same bytes, and the checkpoint is clean again. The resend resumes the same
session, with its message in it once, instead of rebuilding the history.
A turn that answered, called a tool or had any MCP callback stays dirty.

A tool shown from its MCP callback before its transcript row waits up to
`tuiRuntimeCallbackRowWait` (2s) for that row, then `tuiRuntimeUnstreamedQuiet`
once a row of its message comes (at once when its row was read already).
The rows carry the message's usage and its parallel calls, so both stay
with the request that showed the call. A row that comes after that wait
is counted with the next request.

Claude Code's auto mode classifier is refused 400 with
`x-should-retry: false`, before any native run
(`tuiRuntimeAutoModeClassifier`: no tools, only user messages, the first
beginning `<transcript>\n`). Auto mode asks the API to review each action
and reads `safeguard_results`; a TUI run's native Claude Code keeps that
verdict (its transcript has none), so the client classifies each action
locally: its whole transcript in a request the PTY types as one prompt
block, written to the cache again every time (about 300k tokens a call on
a long session). Refused, Claude Code asks the user about the action, or
stops the turn after several in a row; nothing runs unreviewed. Auto mode
wants the account set to `standard`.

A completed reply is reused only for the same request semantics: canonical
tool arguments, result error flags, media contents, safeguards and generation
settings participate in its replay key. This strict replay identity is separate
from checkpoint matching, whose existing reply anchor permits a client to
rewrite or compact an earlier prefix.

Rebuilding pairs tool traffic across consecutive assistant and user messages,
so split parallel calls keep all their matched results. A result whose call was
removed by compaction is preserved as labelled historical output with its
error status and images, rather than emitted as an invalid orphan tool result.
Visible mismatched tool handoffs still fail with 409.

## The caller's instructions as the system prompt (`claudeLeanPrompt`)

By default a run keeps Claude Code's own system prompt, and the caller's
instructions open its first prompt inside `<external_system_instructions>`
(`tuiRuntimeRenderInteractiveExternalInstructions`), or the historical and
read-only bootstraps' prompts. With Settings' Short Claude system prompt
on, as for the [standard bridge](claude-subscription-bridge.md#the-callers-instructions-as-the-system-prompt-claudeleanprompt),
`serveLite` and `serveMessagesInner` mark the request lean
(`tuiRuntimeLeanPrompt`), and every launch, a resume or fork included, is
given `--system-prompt-file=<run temp>/system.md` (0600; one argv, since the
wrapper doesn't know the flag's arity). The file holds `tuiRuntimeLeanSystem`:
the caller's instructions without the client Claude Code's billing line.
The prompts then carry only what is the turn's own: the current system
notices (in `<external_system_instructions>`, none when there are none,
`tuiRuntimeImportInstructions`) and `tool_choice`
(`<current_turn_constraint>`). A Desktop suggestion run, which is given no
instructions, is lean with an empty system prompt; Claude Code 2.1.308 uses
a given prompt even when it is empty.

A session holds its instructions in one place or the other, so lean is part
of `tuiRuntimeInstructionKey` and of the run-matching keys
(`tuiRuntimeTurnKey`, the loose turn, through `tuiRuntimeLeanIdentity`). A
checkpoint, point or parked run of one mode is never resumed by the other:
after the setting changes, a conversation's next turn is rebuilt from the
request, as after its instructions change. The keys of runs not lean are the
bytes they were, so their checkpoints stay valid.

A run keeps the mode it was started in. A request matched to a live run
(its tool results, by call id) takes that run's mode
(`tuiRuntimeKeepRunMode`), and `interactiveEquivalentContext` compares the
request in the run's mode (the snapshot's `lean`): the setting changing while
a tool runs neither refuses the results with 409 nor lets the run go. That
turn's checkpoint is the run's mode, so the conversation's next turn is the
one rebuilt.

## A process kept for the next turn

A run started for a request whose turn may be followed by its
conversation's next (`claudeTuiIdleSeconds` > 0; not a schema answer, a
read-only recovery or a repaired tool round) launches the wrapper with
`--desplega-serve`. The wrapper then takes its turns as control lines on
stdin, one JSON object a line (`serve-protocol.ts`): `{"op":"submit",
"segment","input"}`, `{"op":"shutdown"}`. It emits `bridge_ready` once
Claude Code's input box takes a prompt again and `bridge_accepted` for
each turn typed in, beside each turn's ordinary stream-json lines and its
terminal result. `dispatchServe` reads that stream for the process's whole
life and hands each native turn's lines to a reader of its own
(`readInteractiveOneTurn`), so a turn's end is not the process's; the
Stop hook names the turn in flight in its `stop-event.json` (the run
folder's `turn` file), so a Stop left from an earlier turn never completes
a later one. While a serve run waits at its input box, the wrapper turns
off Claude Code's own idle actions (`IDLE_QUIET_SETTINGS`: prompt
suggestions, the away recap, idle compaction), any of which could type
into the box a prompt is pasted in or move the session's last row.

After a complete non-tool reply, the run is kept idle
(`tuiRuntimeSubscriptionBridge.hot`, by the strict prefix digest its
session now ends at) for `claudeTuiIdleSeconds` (default 60s, 0 keeps
none). The next request is typed into that same process only when it goes
on from exactly that prefix: the request's history up to the reply, the
reply as its client was told it (recorded by `tuiRuntimeReplyRecorder`),
then new user input — matched by `tuiRuntimePrefixOf` over
`tuiRuntimePrefixScope(owner, caller key)`, so no outer session header is
needed and two callers of one account never continue each other's native
session. The launch must also match what a typed-in turn cannot change
(`tuiRuntimeHotConfig`: account, caller, model, instructions and their
place, effort, thinking, the MCP tool definitions byte for byte, native
search, safeguards); a mismatch starts a new native session instead. One
process serves one request: a claim removes it from the pool before
anything is typed in.

A turn the client gave up on, a failed one, a read-only-signaled one, or
one whose session end is in any doubt is never kept: its process is ended
and its cut points stay as they were. A cancellation acts only on the
turn it belongs to (`letGoServeTurn`, by turn number), so a late cancel
never kills a turn already handed to the next request. An idle process
still counts in `claudeRoom` (it is not a served HTTP request), is the
first let go when another needs room (`tuiRuntimeLetGoIdleForRoom`), is
bounded per bridge (`tuiRuntimeServeIdleMost`), and its TTL timer carries
a generation so a stale timer never kills a newer wait or a claimed turn.
Nothing is said to Claude Code while it waits, and the wait is not tied to
the upstream cache's TTL. Tests: `TestClaudeTUIRuntimeServeNextTurnSameProcess`,
`TestClaudeTUIRuntimeServeStrictPrefix`, `TestClaudeTUIRuntimeServeIdleTTL`,
`TestClaudeTUIRuntimeServeClaimBeatsTTL`, `TestClaudeTUIRuntimeServeLateCancel`,
`TestClaudeTUIRuntimeServeIdleBounds`, and the real
`TestClaudeTUIRuntimeRealServe`.

## Prompt-cache continuity

What a request goes on from is found by its prefix in its scope, with or
without a session header: the idle process at that prefix, a native
checkpoint, or a run's tool round (above). A request with no scope runs
stateless and rebuilds the supplied history; live tool results can still
find their run by call ID. A session header (`X-Magpie-Session` or an agent
session header recognized by `sessionOf`) still names the legacy outer
checkpoint, read after those, and the per-conversation retry, cancel and
tool-journal bookkeeping. Body metadata and `prompt_cache_key` are not
checkpoint IDs.

The request's history is authoritative. A changed first user message
(client compaction or edits) does not remove its session identity. If it
cannot safely resume, the bridge rebuilds from that request and saves the
new checkpoint; subsequent turns can resume it, including after a gateway
restart. Client compaction needs no agent-specific summary recognition or
branch store; the explicitly identified activity side asks are isolated as
described above.
Forks sharing a session ID go on from their own cut points (above), side
by side. Explicit
`x-claude-code-agent-id` subagents use an independent outer session keyed
by a SHA-256 hash of the length-prefixed conversation ID and agent ID
(`tuiRuntimeLiteOuterSession`). The same pair can resume its own checkpoint;
different agents or conversations keep separate checkpoints without changing
the parent checkpoint. The optional parent-agent header does not change this
identity. Without a conversation ID, subagents still run stateless. Desktop
compaction/suggestion and one-message other-model helper routing remain separate. An unmarked helper sharing the parent's
session ID cannot be distinguished from an edited history by its text.

The cwd remains stable across resumes and stateless slot reuse, auto memory
is disabled, and the bridge keeps Claude Code's 1-hour cache setting. A model,
tool definition, system-context or conversation change can still alter the
upstream cache prefix. Rebuilding preserves history for correctness and can
require a fresh cache write; changing between standard and TUI also rebuilds.
The gateway preserves reported cache reads, writes and 1-hour writes, and
counts repeated transcript rows of one upstream message once. These counters
and stable-prefix tests do not establish Anthropic's live cache hit rate.

Instruction identity and runtime settings are independent. A resumable history
with the same rendered instructions resumes the same native session and sends
only the new suffix, even when tools, tool choice, effort or output schema
change between completed turns. Each new wrapper receives the current MCP
definitions and launch settings; the definitions are every tool sent,
whatever `tool_choice` offers (held tools, above). A tool choice
(`required`, `name:`, and `none` with tools sent)
is a `<current_turn_constraint>` placed before the current request of every
prompt kind (first turn, rebuild, resume, parked copy), never inside the
instructions, so it binds that request only; a read-only recovery turn, which
drops it, therefore keeps the request's instruction key. Changed instructions
rebuild from the client's current
history; no `external_context_refresh` text is appended to an old transcript.
Copying a parked session for tool results likewise sends only the new turn,
since the copy already contains its instructions. A live MCP handoff still
checks model, instructions, tools, tool choice, output schema, thinking and
effort separately; only the existing verified additive-tool update may relax
that check. Fingerprints of individual fields keep prompts out of diagnostics;
there is no combined configuration key. Request/history replay keys remain
separate from these checks.

A rebuilt session can ask for a tool call again: a write or a command may
be proposed a second time. Nothing here makes a side effect happen exactly
once; the tool journal and the reasons the log gives are what there is.
Claude Code's transcript is what every reply is read from: a run is
refused, saying why, when `CLAUDE_CODE_SKIP_PROMPT_HISTORY` is set or the
account's `settings.json` has `cleanupPeriodDays: 0` (`tuiRuntimeTranscriptOff`).

## Turning it off

Set every account back to `standard` (`magpie claude-code mode <account>
standard`) and restart the gateway. A conversation does not go on across
the two modes: its next turn on the standard bridge is told the whole
conversation.

## Verification

The review-fix checks and remaining full-suite failures are recorded in
[Claude TUI review verification](../claude-tui-review-verification.md).

```sh
go test -tags nogui ./internal/gateway/ -run '^TestClaudeTUI' -count=1
go test -race -tags nogui ./internal/gateway/ -run '^TestClaudeTUI' -count=1
go test -tags nogui ./internal/provider/ -run 'ClaudeMode' -count=1
go test -tags nogui ./internal/gui/ -run 'TestClaudeModeRoute|TestSettingsSaveKeepsWhatItDoesNotSend' -count=1
go test -tags nogui ./internal/cli/ -run 'TestClaudeCodeMode' -count=1
go test -tags nogui ./internal/plugin/ -run 'TestBunPath' -count=1
go test -tags nogui ./internal/claudebridge/ -count=1
(cd internal/claudetui/wrapper && $BUN test)
# the real Claude Code, tmux and Bun against a local stand-in for Anthropic
MAGPIE_CLAUDE_TUI_REAL=1 MAGPIE_TUI_BUN=<bun> MAGPIE_TUI_CLAUDE=<claude> \
  MAGPIE_TUI_MAGPIE=<a built magpie> go test -run '^TestClaudeTUIRuntimeReal' ./internal/gateway/
```

`TestClaudeTUIRuntimeRealClaudeTUI/cache_prefix` compares the real CLI's outgoing tools,
system instructions (apart from its billing metadata), and previous message
content before and after a checkpoint resume. Cache marks can move to a later
boundary; equivalent plain-text string and block-array forms are normalized.
The stand-in supplies no evidence of Anthropic's server-side cache hits.

`TestClaudeTUIRuntimeRealServe` keeps the real Claude Code for the next
turn: the next turn is typed into the same process (same upstream session
id and message prefix), nothing is asked of Anthropic while it waits, and
once its TTL ends the process the next turn resumes the native session
from the reply's cut point. It asserts same-process continuation, not
Anthropic's live cache hit rate.

`claude-mode.test.cjs` exercises the Providers editor's mode selection,
persistence across reload, failed saves and restoration to standard in
Chromium and WebKit, all five languages, at 1100 and 420 pixels. The neighboring
account-cap and Claude auth-status flows share its verification run.

Not verified: a real Claude subscription (the real test answers from a
local stand-in), live-vendor cache hit rates, or the desktop's native webview.
