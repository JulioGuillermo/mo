# Decisions

## Context budget

- The built-in system prompt is four lines plus working directory, OS and date (~90 tokens), then
  how to see a part of a tool's output (~90 tokens), said once there for every tool with offset and
  limit, so no tool's description repeats it and a model knows before its first call; a custom
  prompt keeps it. The 15 tool definitions are ~7.2 KB (~1,800 tokens) in full mode. Tool
  descriptions stay short; parameters carry no description: their names must be enough for a model
  that reads nothing else. The one exception is ui's tree, an object whose shape no name could say,
  which small models otherwise sent without types. What an action takes is in the tool's `help`
  action, asked when needed, not sent every time.
- ask and ui say when each is the one: ask waits for an answer to a question; ui is for something
  the user works with on their own, a form, a panel, a small tool, that its script runs without
  the model.
- Requests that fail at the network level are sent once more; llama-server closes keep-alive
  connections after streaming, and a repeated model request has no side effect.
- No limit without a way past it. Every tool that returns text takes the same view fields, applied
  by the registry to what the tool returns: `offset` (negative from the end), `limit` (2000 lines,
  200 for `web_fetch`), `col`, `width` (2000 bytes a line), `match` and `numbered`. What is left out is
  said with the `offset` or `col` that shows it. Seeing another part runs the tool again: listing,
  grep, git and web_fetch are cheap, and a page stays cached. The fixed caps (500 entries, 200
  matches, 400 blame lines, 8 KB pages) are gone.
- Output of other tools, MCP's, is cut to `tools.max_output` (10 KB) keeping 60 % head and 40 %
  tail: commands put their summary and errors at the end, files and listings the useful part first.
- No line numbers unless asked with `numbered`, everywhere alike: `edit` matches text, not lines, so
  numbers would mostly cost tokens. With `match` they are always there: the place is the point.
- One tool per subject, with `action` where it does several things: `bash` runs, reads output and
  kills; `memory` keeps notes and searches them and past conversations. `action` defaults to run in
  `bash`, so a plain command call is what every model expects.
- Nothing a command printed is lost: every `bash` call is a job whose output goes to disk in the
  conversation's folder, so it can be read later by lines or searched, also after a two-hour build
  that would cost as much again. `web_fetch`, `read` and `grep` are not kept: doing them again is cheap.

## Tool modes

- `full` sends every tool with its description, `compact` drops tool and parameter descriptions
  (names and schemas usually say enough to a capable model), `search` declares only the
  `always_loaded` tools and the search tools.
- Search mode has `tool_list` (names only, filtered by words of the name or description), and
  `tool_search` (what the matching tools do and their parameters, by keywords or `select:`). Names
  are cheap, so the model can look around before paying for descriptions. `tool_search` no longer
  lists the hidden tools in its own description: that list grew with every MCP server.
- Built-in tools are also found by keywords of their own (`internal/tools/keywords.go`): synonyms
  and the topics tools share, so "file" finds read, write, edit, ls, rm and grep, and "internet"
  web_fetch and web_search; some in Spanish. The model never receives them, so descriptions stay
  short, and a description emptied in the config is found all the same. A query word counts once
  per tool: 4 in its name, 2 as one of its keywords, 1 inside a keyword or in the description, so
  the tool that has more of the query's words comes first and a longer list gains nothing. An MCP
  server's tools bring their own descriptions and no keywords.
- `tools.load = "context"` (default): what `tool_search` returns stays in the conversation as its
  result, and the model calls those tools through `tool_call {name, args}`. The system prompt and
  the declared tools never change, so the prompt cache holds and no request carries more. A
  wrapper is needed because llama-server and Anthropic only take calls to declared tools.
- `tool_call` is unwrapped before anything else: approvals, rules, the loop guard and the UI see
  the tool it stands for, so it is no way around a confirmation.
- `tools.load = "declare"`: the tools found are declared from the next request on, as before, for
  providers that handle the wrapper badly. What is declared is read from the `tool_search` calls
  in the history, not kept apart, so resume, rewind, fork and `/new` declare what that
  conversation found. After a compaction the search calls are gone and so are the declarations.
- A call to a tool that exists but is not declared still runs, with the usual approvals.
- `always_loaded` is `read`, `edit`, `write`, `bash`, `ask` and `memory` by default: the core of
  editing code; `write` because `edit` cannot create a file; `bash` covers `ls`, `grep`, `mkdir`
  and `rm`, and the default allow rules let its reading commands through; `ask` and `memory`
  because a model that does not see them does not think of looking for them, so it guesses
  instead of asking and never finds what earlier conversations and memories hold.

## Context and compaction

- **Reasoning goes back as `context.keep_reasoning` says**: `turn` (default), `off` or `all`. `turn`
  sends the model the reasoning of the turn in progress, from the user's last prompt on, and none of
  the turns before: between its tool calls it needs it, and Gemma 4's guide says not to cut it
  there, while Qwen's template drops that of earlier turns anyway and tool calls lose their
  arguments in agent loops when the current one goes missing. `off`, the only choice before, cut
  also that of the turn in progress; `all` sends everything, which costs context. The history keeps
  every reasoning whatever is sent. Files that have `true` read as `all`, `false` as `off`. It
  reaches OpenAI-compatible servers as `reasoning_content`; Anthropic never gets it.
- Context window: `context.window`, else llama-server's `/props` `n_ctx`, else 32768 for local
  servers and 200000 for Anthropic.
- The size used is the provider's token count at the last response plus 4 bytes per token for
  the messages added since (tool results, the new prompt). With no count, it is all estimated.
- At `compact_at` (0.75) of the window the agent summarizes before the next request. The summary
  request is the history rendered as a plain transcript (tool results cut to 2 KB each, the whole
  cut to 60 % of the window) with no tools: with tools offered, small models answered with a tool
  call instead of a summary, and the transcript always fits.
- The turn in progress is kept verbatim when it takes under 30 % of the window. Otherwise it is
  summarized too and the user's current request is repeated after the summary, so the model does
  not redo finished steps.
- No new automatic compaction until the context has grown 10 % of the window past the size right
  after the last one, so a prompt that cannot shrink enough is not summarized before every request.
  A failed automatic compaction lets the turn go on and tells the user. A full window always tries
  again, unless the last compaction could not get below the window, where it cannot help.
- The request repeated after a summary is the user's original prompt, kept by the agent, not the
  first message of the history, which after a compaction already holds the previous summary.
- `compact_at = 0` turns automatic compaction off; `/compact` still works.
- `context.strategy = "drop"` is the other way to make room: whole turns are removed from the
  start, oldest first, until the context is under 75 % of the threshold, so it does not have to
  drop again on the next request. A turn starts at a user message, so no tool result is left
  without its call, and the turn in progress is never touched. It costs no model call and keeps
  the recent messages verbatim, but what was dropped is gone; `/compact` still summarizes.
- The model can ask for compaction itself, with the `ctx` tool: `status` reads the state, `compact`
  and `write` queue an ask that applies before the next step of the loop, never inside the tool
  call, where the early calls running in goroutines could race it and the tool calls left pending be
  lost. `write` takes the summary the model wrote itself, putting it in the history with no request
  asked for it. `continue` left out or true, the turn goes on after making room; false ends the
  turn there, for when the next task comes from the user. `context.tool` picks the reach: `full` by
  default, `status` for status alone, `off` for none, as `tools.disabled` can also do.

## Memory

- One `memory` tool (list/read/write/delete) instead of four, to keep the tool list small.
- Files live in `memory.dir` (`~/.local/share/mo/memory`): `global/` and `projects/<dir>-<hash>/`.
  The hash of the full path keeps `/x/a-b` and `/x/a/b` apart.
- Memories are not put in the system prompt, not even their first lines: most are of no use to a
  given request and every request would carry them. The model finds them with `memory search`,
  or `memory list`, when it needs them.
- Writing or deleting a global memory always asks: a prompt-injected model could otherwise plant a
  note that reaches every future session in every project. Project memories do not ask.
- The memory folder is a protected path for `write`/`edit`, and the project file cannot move it.

## Providers

- Two protocols only: OpenAI chat completions (every local server speaks it) and Anthropic Messages.
  Gemini, Bedrock and Vertex can come later as more adapters behind `llm.Provider`.
- `anthropic` takes an API key only. A Claude account's sign-in is the separate `claude-code`
  provider, asked for by the user: Anthropic's terms limit it to Claude Code and have blocked other
  uses since 2026, so it can stop working. It signs in with Claude Code's OAuth client (token
  endpoint speaks JSON, hence `oauth.json`), sends the `oauth-2025-04-20` beta header, and puts
  "You are Claude Code, Anthropic's official CLI for Claude." first in the system prompt, which
  the API requires for these tokens, then a line saying the model runs inside mo and that mo's
  instructions take the place of Claude Code's. `preamble = false` leaves both out, at the risk
  of the API refusing the tokens; the bridge line is checked by tests, not against the API.
- `codex` is the Responses API as the ChatGPT backend serves it (`chatgpt.com/backend-api/codex`):
  system prompt as `instructions` (never empty), `store: false`, no `max_output_tokens`, and the
  ChatGPT account id, read from the access token's own claims, as a header. Reasoning items are
  not sent back, so the model re-reasons each turn.
- Antigravity is a third protocol, `cloudcode`: Gemini's own format inside the envelope of Google's
  Cloud Code Assist API (`v1internal:streamGenerateContent`), the one Antigravity speaks. It signs
  in with Antigravity's own OAuth client (id and secret are public, from its app), through the
  browser flow with a fixed loopback redirect (`oauth.redirect_url`), since that client has one
  registered. mo keeps its own token; it does not read opencode's or the IDE's. Only the `daily`
  sandbox endpoint serves it for a plain account: prod answers 429 and autopush 403. The request is
  sent as Antigravity's (`requestType: agent`, its system preamble and user agent), since that is
  what the API expects. A line right after the preamble says the model runs inside mo and that mo's
  instructions take the place of Antigravity's, so it does not read two identities. Both go with
  `preamble = false` on the provider, which the provider's form offers; on by default, as the
  API's expectations are not known for every model. Function calls keep their thought signature in `ToolCall.Extra`; a call
  without one gets Gemini's skip value.
- Anthropic requests mark the system prompt, the last tool and the last message as cache
  breakpoints, so every turn rereads the shared prefix from the prompt cache.
- An answer a provider's safety filter stopped (Anthropic's `refusal`, OpenAI's `content_filter`
  and refusal text, Gemini's `SAFETY` and blocked prompts) ends with a note saying so, and a turn
  that ends with no text and no call gets such a note as its answer. Both are drawn red on a dark
  red band and stay in the history, so the model knows its answer was cut.
- A failing HTTP answer keeps its status, headers and body. Limits are told apart only by what the
  provider names: Claude's subscription headers (5-hour or weekly, with the reset), Codex's
  `usage_limit_reached`, OpenAI's `insufficient_quota`, Gemini's `RESOURCE_EXHAUSTED` without a
  short retry. Those end the turn, said plainly with when they lift, the provider's error folded
  under them. Short ones (`rate_limit_error`, `rate_limit_exceeded`, `overloaded_error`, a bare
  429, 529 or 503) are sent again 3 times after the wait asked, a minute at most, else 2, 4 and 8
  s, and only when nothing of the reply came yet, so no text shows twice. Any other error shows
  as it came.
- Tool arguments cut off by the output token limit become `{}` plus `ToolCall.ArgsError`. Sending
  the broken JSON back would make every later request fail; the error tells the model to split the
  work.
- A stream fragment without `index` continues the last tool call unless it carries an id or a name.

## Safety

- The project file `.mo/settings.toml` may come with the repository, so it cannot change provider
  URLs or keys, define providers, pick a provider that needs a key (that would send the code to a
  paid cloud), move the memory folder, remove tools from `confirm` or `disabled`. It can pick a
  keyless provider, set models, tool mode and context settings, and add confirmations or disabled
  tools.
- A project file the user saves from `/settings` is trusted while its bytes stay the same: its
  sha256 is kept by path in `~/.local/share/mo/trusted-projects.json`, outside the repository.
  Trusted, it may also pick any provider and say which tools to confirm or disable. A pull or an
  edit by hand changes the hash, and the file is held back again until the user saves it; mo says
  so at start only when that changes something. Copying a trusted file to another folder does not
  carry the trust, as the path is part of the key.
- `write`, `edit`, `mkdir` and `rm` always ask, also with `-y` and after "always", when the path
  lands outside the working directory or on a protected path: mo's config, anything under a `.git`
  directory, or a hidden entry of the home directory. That closes the way from a prompt-injected
  model to `~/.bashrc`, git hooks or mo's own config, also when mo runs from `$HOME`.
- Paths are compared after resolving symlinks, so a link in a cloned repo cannot point the check
  elsewhere. `rm` resolves only the directories above the target, since it removes a link itself.
- Tool arguments must use the schema's names exactly. Go's JSON decoding ignores case, so `"Path"`
  would otherwise reach the tool while the guard read `"path"`.
- `rm` refuses `/`, top-level directories, the home and working directories and anything above them.
- `bash` runs in its own session (`setsid`): no controlling terminal, so password prompts fail at
  once instead of hanging, and a cancel kills the whole process group. Its output buffer keeps
  1 MB of head and tail, so `yes` cannot eat the memory. A background child holding the pipe open
  ends the call after 2 s as a success.
- Enter presses the selected button, and "No" is selected first: approving takes `y`, or moving to
  "Yes" on purpose, so typing into the input cannot approve a command by accident.

## Permissions

- Four modes, strictest first: `ask`, `edits`, `auto`, `all`. `edits` is the default and is what mo
  did before modes: `tools.confirm` asks, file changes in the working directory do not. `ask` adds
  file changes and memory writes; reading never asks, it is what the model needs to do anything.
- Rules apply to the tools that run arbitrary things, `bash` and `web_fetch`. Other tools in `confirm`
  (`rm`, MCP tools) keep "always this session", per tool.
- A script is split with mvdan.cc/sh, the parser of shfmt, not by hand: quotes, `$(...)`,
  backquotes, loops and heredocs are where hand splitting lets a second command slip past a rule
  for the first. Every simple command must be allowed. A script that does not parse asks.
- Words are matched with their quotes removed; a word with an expansion stays as written
  (`"$HOME/x"`), so a rule naming a path cannot be met by a variable that points elsewhere.
- A command writing to a file through a redirection asks even when a rule allows it, since
  `echo *` would otherwise allow `echo x >> ~/.bashrc`. `/dev/null` and `2>&1` do not count.
- Deny rules ask in every mode, also `all`, and the question offers no "always". They do not block:
  the user may still want to run the command once.
- `*` alone matches any words or none, so `ls *` takes `ls`; inside a word it does not cross a
  space, so `git log*` does not take `git log -p`. `re:` covers the rest.
- Per-folder rules live in the user file under `[permissions.projects."<path>"]`, never in the
  repository, trusted or not: a cloned project file with `allow = ["*"]` would run anything. The project file may add
  deny rules and pick a stricter mode only.
- Rules added from a question are saved at once, without waiting for `/settings`. With no
  `allow` list in the user file yet, the defaults are written first, so adding one rule does not
  drop the built-in read-only ones.
- `auto` asks the session's model in a separate request with only the user's request (cut to
  2000 characters), the working directory and the commands; no tool output, so injected text
  cannot vouch for itself. The answer must start with SAFE or UNSAFE; anything else asks. A command
  judged safe is not judged again in the session. Each judgement costs one request; rules avoid it.
- The mode chosen with shift+tab stays when `/settings` is saved, unless the saved settings change
  the mode to start in.
- On a narrow terminal the status line drops, in order: the shift+tab hint, the provider, the
  prompt speed, the token counts, the generation speed, then shortens the context bar; the mode,
  model and context share stay.

## TUI

- Full screen (alt screen) instead of inline: the conversation is a viewport that follows the end
  unless scrolled up, and the input (shaded) and the status line always hold the last rows. The
  price is the terminal's own scrollback: the conversation is gone from the screen after quitting.
  Kitty image uploads are sent to the terminal once and only their placeholders stay in the
  transcript, so redrawing never re-sends an image.

- The user's messages print as a full-width shaded band; commands and approvals show their command
  on shaded lines, and an approval is a framed question with its keys in colour.
- The command of a `bash` call is coloured as shell code on its shade, as the approval's is: folded
  (the first lines, a long one cut), open (all, wrapped) and while the model writes it. Only a command:
  what bash shows for a job's output or help, and the long summary of another tool, stay plain.
  An `edit` open shows what each change took out and put in, the `edits` of several as the `old` and
  `new` of one: red lines for what goes, green for what comes, each coloured by the file's language,
  and a `write` its content; folded, `+N −M` or the lines written.
- What `read` gave of a file whose language is known (by its name, as for a write) is coloured too,
  on the shade of a file: the first four lines folded, all of it open up to 3000, the rest
  counted. The numbers of the lines, when read gives them, are a column apart from the code, so
  the colouring does not take them for it, and the line that says where a part ended stays dim.
  A long line wraps into rows, the number on the first, and the rows are coloured as one text so a
  string or comment across them is. An error, an empty file, a file whose language is not known
  and what read says of a part that is not there are shown as any result.
- **Code is coloured in pieces, and only those the screen needs** (`internal/tui/codeview.go`).
  Measured, recognising the syntax costs about 1.4 ms for each KB (chroma) and painting 0.7 more:
  100 KB took 0.2 s, 1 MB 2 s, so a long `write` froze the screen on opening and again at each
  redraw, and a window of the last lines of a text that is written, coloured by itself, lost the
  string it began in. Now:
  - A text is cut into chunks of 150 to 600 lines at places a string or a comment is unlikely to
    be open: a line with no indent after a blank one, with nothing open (a triple quote, a fence, a
    raw string, a block comment, by a guess that only costs a chunk of another size). Each chunk is
    recognised by itself and kept by its content (and the number of its lines, so no lines and a
    blank one are not the same), in a cache of 2 MB of text, so drawing again at another width, or
    on another background, recognises nothing.
  - Only the rows in view are painted. The text of a block with more than 400 rows of code, the
    content of a write or what read gave, holds them as plain rows, as many lines as painted ones
    are, so counting, finding and copying read it as any text; the screen takes the rows it shows
    from `lazyRows.render`. Opening a write of 5.5 MB takes 0.24 s, and painting the screen 3 ms.
    The cap of 3000 lines read had is gone.
  - The last lines of what the model writes (write, edit and bash) are the last rows of the text
    coloured with the lines above them, from a safe place 40 to 250 lines back: a string it began
    in is known, so the python in a `python3 -c "…"` stays a string and does not turn to shell as its
    quote leaves the window. The lines that are complete are recognised in chunks of 40, only the
    last of which grows; the line still being written is coloured by itself, and exact when it
    ends. Cost does not grow with the length of the text.
  - An edit's diff takes the colour of each line from the old text or the new one coloured as a
    whole, so what a raw string or a comment holds across lines is known.
  The file viewer (`/view`) uses the same pieces.
- A grep result is drawn with its files in colour, the numbers of the lines dim, the text the pattern
  matches marked (the pattern as the call had it, ignore_case too) and the lines around a match dim;
  folded the first four lines, open all of them wrapped.
- Attached files are found in the prompt itself (paths, quoted or with escaped spaces, that exist
  as regular files), so pasting and dropping work in any terminal. Images (png, jpeg, gif, webp, up
  to 8 MB) go with the message; images marked in read and MCP results follow the tool results as a
  `[mo]` note, which drop, compact and the loop guard never take for the user's prompt. A request
  that fails while the history holds images is sent once more without them.
- Speeds are llama-server's `timings` when present, else measured: prompt tokens over the time to
  the first piece, answer tokens over the rest. A cached prompt reads as fast.

- Inline, not alternate screen: finished output goes to the terminal's own scrollback, where
  selection, search and copy work as usual. Only input, streaming text and status are redrawn.
- The agent goroutine prints with `Program.Println`, which queues in the program's message channel.
  Printing through `tea.Println` commands from `Update` would run each command in its own
  goroutine and could reorder lines.
- Quitting while a run is active cancels it and waits up to 3 s so running commands get killed.
  Prints from the agent stop once the program has exited, because `Program.Println` blocks forever
  when nobody reads the channel.

## Settings and detection

- Every key of the config file has a place in the UI, so the file is never the only way:
  `/settings` holds the single values, `/providers` and `/mcp` the lists, each a picker form that
  opens an edit form for one entry. The project's own settings are the second screen of `/settings`.
- `/settings` is a huh v2 form embedded in the inline UI: model, tools, context (with the token
  cost of the system prompt and of each tool), tool descriptions, loop guard, web, memory and
  display. Descriptions cover the MCP and plugin tools too, compared with each tool's own; saved
  ones of tools not loaded now are kept.
- A provider entry keeps only what differs from its preset, since the file is laid over the presets
  field by field. The same layering means a preset field cannot be emptied from the file: emptied
  in the form it falls back to the preset. For keys that does not matter, as `api_key` and then
  `api_key_from` win over the preset's `api_key_env`. An empty key field keeps the saved key;
  forgetting it is its own choice. Deleting a preset's entry resets it; deleting the provider in
  use goes back to auto. The provider in use takes a top-level `model` into its own entry, and
  choosing another provider leaves the top-level model behind, since it would override any choice.
- Secrets typed in a form are never shown again: key fields are password fields, empty keeps the
  saved key, and MCP environment and header values show as `••••••` unless they only read the
  environment (`${NAME}`, `Bearer ${NAME}`). Leaving `••••••` keeps the saved value.
- MCP edits reconnect the servers: a new hub is connected and the session built on it, and it
  replaces the old one only once the file is saved; if saving fails the new hub is closed instead.
  A hub that connects after mo closed its hubs at exit is closed as it arrives. Ceiling: any MCP
  change restarts every server; reconnecting only the changed ones is the way out if it matters.
- The setup screen at start replaces the fatal "no provider" error in interactive mode, only for
  errors about the provider; any other bad setting fails as before. It shows the error, and offers
  the providers mo knows or found (asking the key of one that needs it, even when a key is set,
  since the set one may be wrong, and a model), a new one with the same fields as `/providers`,
  going on anyway (only with a session that was built and just does not answer) and quitting.
  Each pick is built and checked before it is saved. A pick that was built but does not answer
  becomes what going on keeps, and the next round starts from it; a pick that could not be built
  is not kept. A provider is checked by listing an OpenAI-compatible server's models (3 s), and a
  404 there counts as an answer; an Anthropic key is only checked when used. One-shot mode keeps
  failing fast instead.
- The form starts from the defaults plus the user file, not from the session: a provider picked
  with `-p` or by a project's settings is never copied into the global config. Provider and model
  are written only when changed in the form; a typed model goes where the file already keeps one
  (top-level `model`, else the provider's entry); an empty model keeps following the server.
  Everything else is written only when it differs from the defaults.
- Saving first builds a session from the edited settings and writes the file only if that works,
  so a provider without a key never ends up saved as the default.
- Model suggestions are gathered once when the form opens: the provider in use (with its key) and
  the local servers detection already asked. Nothing is requested while moving through the list.
- While the settings load or save no run can start, and agent messages bypass the form.
- "Always" approvals do not survive a settings change; the new confirm list decides.
- The file is encoded from a map of the fields that are set, not from the struct: the TOML encoder
  drops empty lists with `omitempty`, and `confirm = []` and `compact_at = 0` must survive.
- After saving, the session is rebuilt from the files and takes over the conversation, so a change
  of provider, tools or prompt applies on the next message.
- A key comes from the first of `api_key`, `api_key_from` and `api_key_env` that is set: a login
  picked for a preset must win over the preset's own variable.
- Detection reads env keys, probes keyless local providers in parallel (500 ms each), and reads
  codex and opencode files. Keys from those files stay there: the config gets `api_key_from`,
  resolved when a request needs it. OAuth subscription logins are reported, never read for a key.
- A codex `OPENAI_API_KEY` stored next to a ChatGPT login is used only when `auth_mode` is
  `apikey`: some codex versions mint that key from the subscription login.
- An imported provider keeps the preset's address but none of mo's own key settings, so the key
  it uses is the imported one.
- An opencode provider with a literal `apiKey` is listed but not imported, to avoid copying it.

## Web

- `web_fetch` keeps the article readability finds, else the whole page, converted to markdown with
  absolute links, and shows 200 lines unless the model asks for more, so a long page costs what
  it actually reads. The last 16 pages are cached per session.
- `web_fetch` asks by default: a prompt-injected model could send what it read to any URL. Reading on
  in a page already fetched does not ask again. Redirects are followed within the same host only;
  one to another host ends the fetch with its target, which then goes through approval itself,
  so an approved public URL cannot bounce to localhost or a metadata address.
  A hostname that resolves to a private or loopback address is not refused: the approval shows the
  host, and refusing them would keep fetch away from the user's own dev servers.
- `web_search` does not ask: its queries go to the configured engine only. Its client never
  follows redirects, since a DuckDuckGo `!bang` answers with a redirect that would carry the query
  to another site. Searches stop after 30 s and read at most 2 MB.
- DuckDuckGo's HTML page is the default search because it needs no key; it can answer with a bot
  check, and the error says which backend to configure instead.
- `[web]` is user-only: a project could otherwise point searches, and a key, at its own server.

## MCP

- The official Go SDK. Servers are connected in parallel once at startup (20 s each) and kept
  across settings changes; a failing server is reported and leaves no tools.
- Tools are named `mcp__<server>__<tool>` with unsafe characters replaced, which every provider
  accepts. A name over 64 characters, or one another tool already took after that cleaning, is cut
  and ends in a hash of the original server and tool, so no two tools share a name.
- Calls stop after 5 minutes. A server whose connection broke shows as failed in `/mcp`.
- Closing signals each stdio server's whole process group: started in its own session, the
  helpers it spawns (npx, browsers) would otherwise outlive mo.
- `${NAME}` in env and header values reads the environment; any other `$` stays, so tokens with a
  `$` in them survive.
- They ask before running unless the server has `trust = true`: an MCP tool can do anything.
- stdio servers run in their own session (`setsid`), so they cannot read the terminal, and their
  stderr goes to a log file instead of the screen.
- `[mcp]` is user-only: a project adding a server would be running any command it likes.
- A URL server takes `ca`, a PEM file of authorities trusted besides the system's, for a server
  signed by a private one, or `insecure`, which takes any certificate. Claude Code reaches such
  servers through `NODE_EXTRA_CA_CERTS`, which only Node reads; mo says it per server instead of
  trusting an authority for everything it reaches.
- Images and audio in tool results are only named for now.

## Rendering

- Images go into the scrollback, so they scroll with the conversation. In kitty and ghostty they use
  kitty's Unicode placeholders: the image is sent once (quiet, `q=2`, so the terminal answers
  nothing on stdin) as a virtual placement, and the visible part is ordinary text, one placeholder
  per cell with the image id in its colour. The UI measures and moves it like any text. Inside tmux
  the transmission is wrapped for passthrough.
- Elsewhere, with truecolor, half blocks: two pixel rows per text row. Without truecolor, a name.
- Detection reads the environment only (TERM, TERM_PROGRAM, KITTY_WINDOW_ID, COLORTERM): querying
  the terminal would race with the UI reading the keyboard. Inside tmux, kitty graphics are used
  only when `allow-passthrough` is on, else half blocks. `[render] images` overrides it all.
- Images are checked by their header first and refused over 50 megapixels, so a tiny file that
  declares a huge size cannot exhaust memory. Kitty gets the image scaled to the cells it fills,
  not its full resolution, which keeps the transmission small and the terminal's image store free.
- SVG goes through resvg compiled to WebAssembly, so the binary stays free of cgo. Its own system
  font loading finds nothing, so mo loads one common sans font as data and puts it first in every
  font-family (attribute, style attribute, style element): this resvg tries only the first family
  and drops text whose font is missing. SVG is checked as XML first, since resvg prints its parse
  panics to the terminal; a root without xmlns gets it, one in another namespace is refused. The
  size comes from the viewBox, scaled by an absolute width or height (px, pt, pc, mm, cm, in);
  % and em have no size of their own. The root is rewritten with that size, because resvg scales
  each axis against its own reading of it, and the SVG is drawn straight at the size it is shown.
- Mermaid: mermaid-ascii draws flowcharts and sequence diagrams with box characters anywhere; with
  mermaid-cli installed and kitty graphics, the diagram is drawn as an image, with labels as SVG
  text since resvg draws no HTML labels. Half blocks are too coarse for a diagram. What neither
  draws stays its source.
- Diagrams drawn with box characters are coloured afterwards, as their pictures are: the boxes
  are found as rectangles of box characters, each that holds no other gets the next of a few
  edge colours and its text a light tint of it, those holding others (subgraphs) a quiet grey;
  lines are dim and labels light. Boxes have no background and no room between their text and
  edge: on a terminal, rows are scarce and the colours are enough, and a box takes three rows
  instead of five. mermaid-ascii writes a label over its line, so a piece of line between
  two words of one is shown as the space it was. Marks such as o{ or || are line ends only when
  they stand apart, never letters of a label. Colouring the text it drew keeps mermaid-ascii as
  it is, and works the same for flowcharts, sequence, ER and class diagrams.
- A diagram is drawn as narrow as mermaid-ascii can fit it, its boxes moved closer. One still
  wider than the conversation is kept whole and says so under it; a click on any of its lines
  opens it in the viewer over the whole screen, as drawn, its colours kept, panned by dragging,
  the arrows, hjkl or the wheel, and stopped at its right edge. The click finds it by the line's
  text, which the conversation keeps whole, only cut when shown.
- In the conversation, ctrl+←→ moves the wide diagrams across, each keeping how far it moved and
  stopping at its own edge, so a narrower one does not run on while a wider one does, and both
  come back from where each was. Only with nothing typed: while typing they move by words, as
  alt+←→ always does; ctrl+alt+←→ is the desktop's on many systems. The line under says what
  is out of view on each side. Every diagram drawn is kept by its source, so a right click on it
  can show its code in its place and back, open it whole or copy its code; `s` in the viewer
  shows the code too.
- ctrl+↑↓ scroll the conversation a line. ctrl+h j k l stand for ctrl+← ↓ ↑ → only with nothing
  typed and without vim keys: in the input they delete, make a new line and cut the line, which
  an empty input has no use for; vim keys take them for the panes. A release only clicks where
  its press went down in the conversation, so an option taken from a menu with the mouse never
  clicks what is under it.
- A drawing in an answer, a diagram, an SVG or an image, stands apart from the text around it by
  one blank line; the line under it, its hint or caption, goes with it. mo's own notes start with
  ◇, their lines after the first lined up under it, and stand apart from what came before as
  answers and tool calls do, so they never read as the model's. Arrowheads are drawn as ↓ ↑ ← →,
  which meet their line, in place of the triangles mermaid-ascii ends lines with, which float
  apart from it in most fonts.
- An SVG, or a diagram mermaid-cli drew, is an image sent to the terminal once, which cannot be
  drawn again: its menu shows its code by swapping the text the conversation keeps for the
  image with the code, and back. Diagrams drawn with characters are drawn again instead.
  A resumed conversation draws its answers as live ones are kept: the kitty uploads go to the
  terminal once and leave the block, which keeps only the placeholders and stays as first
  drawn, so its picture can be swapped and is not sent again at each redraw.
- mermaid-ascii is kept in `third_party/mermaid-ascii`, through a `replace`, with one patch
  (its PATCHES.md): where placing each node by its first parent would send an arrow back up,
  as when paths join, a node goes one level past its deepest parent. Only then: in small
  diagrams whose arrows all go forward, its own placement reads better, as its routing of
  arrows that skip levels shares their corridors.
- Node shapes mermaid-ascii does not read are written as the box, round box or decision it does
  before drawing, as links are, so their brackets, slashes and quotes do not show in the text.
- Class diagrams, which mermaid-ascii does not read, are turned into a flowchart it lays out: a
  class is a node of its annotations, name, attributes and methods, parted by marker lines that are
  drawn afterwards as rules across its box, with the blank lines mermaid-ascii puts between a
  label's lines taken out where only vertical lines cross them, and the members on the left. An
  empty part keeps a line, an empty class is its name alone. A relation is an edge pointing as its
  kind does: inheritance thick, realization and dependency dotted, association plain, composition
  and aggregation a line marked ◆ or ◇; cardinalities and its words make the label. Notes, styles
  and clicks are left out.
- Flowchart links mermaid-ascii does not read are written as ones it does before drawing: words in
  a link (`-- text -->`, `== text ==>`, `-. text .->`) go in its |label|, longer links are the
  plain ones, `-.-` a plain line, both-way dotted or thick links plain both-way ones, and `~~~`,
  a link only for layout, two lone nodes. Read as it was, such a link ended up inside a node.
- Images in tool results are written to a file and marked `[image <what>: <path>]`, so the model
  knows where they are, and can show them again with `![](path)`, and the UI draws them. The files
  go to a private directory made for the run (0700) and removed at exit; a shared, predictable
  /tmp/mo-images would let another user read them or plant links.
- Code blocks are tracked when splitting an answer: an image line or a mermaid fence inside, say,
  a README in a markdown block stays text.

## Plugins

- Lua through gopher-lua: pure Go, so the binary stays single and cgo-free. JavaScript (goja) was
  the other candidate; Lua is smaller to embed and to learn for short scripts.
- Only the user's `~/.config/mo/plugins/*.lua` load, in name order; a project never brings code to
  run. The folder is a protected path, so the model cannot write a plugin without being asked.
- Each plugin has its own Lua state with every standard library: `io`, `os`, `package`,
  `debug`, `require` from `~/.config/mo/lib`. The first version kept only base, table, string and
  math so every effect went through the `mo` table, but a plugin is the user's own code and
  `mo.exec` already ran bash, so the sandbox protected nothing and stopped real plugins (an OAuth
  login needs files, sockets and a browser). The `ui` tool's scripts, which the model writes,
  keep the sandbox (`internal/luabox`).
- Only what would break mo's own screen is turned aside: `print` and `io.write` go to the
  plugin's log, `io.read` reads nothing, `os.exit` raises an error and `os.execute` runs with no
  terminal. The rest of Lua behaves as it does anywhere.
- `mo` adds what Lua 5.1 lacks to work with the system: `mo.run` (argv, cwd, env, stdin,
  timeout, stderr apart), `mo.http` (requests with json, headers, a private ca or none, and
  `listen` for one request on 127.0.0.1, as an OAuth redirect), `mo.fs`, base64, sha256, hmac and
  url escaping, `mo.sleep`. They use mo's own Go code, `internal/netx` for certificates as MCP
  servers do, and stop at the call's time limit.
- Lua stays 5.1 (gopher-lua, 7 000 stars, stable). arnodel/golua implements 5.4 and 5.5, with CPU
  and memory quotas, but has 160 stars, one author and a 0.x API; nothing a plugin does needs
  `goto`, `//` or bit operators. A plugin's state costs about 164 KB; a table of a million integers
  32 MB, about twice what PUC-Lua takes.
- A Lua state is not safe to share, so calls into one plugin take turns, each with a time limit:
  10 s to load, 5 s per hook, 2 minutes per tool or command. Waiting for the turn also ends with
  the caller's context, so a busy plugin cannot freeze a prompt and Esc works. Lua code stops at
  its limit; work stuck inside Go (a runaway pattern match) is abandoned 3 s later, longer than
  `mo.exec` waits for its output, and the plugin is turned off for the run, since its state can no
  longer be trusted. A guard turned off keeps blocking, like one that failed to load.
- Plugin output is bounded: `mo.exec` keeps 1 MB of head and tail, `string.rep` refuses results
  over 16 MB, converting a Lua value visits at most 100 000 parts, command output is cut to 64 KB
  and a prompt hook result over 256 KB is ignored.
- Declarations (`mo.tool`, `mo.command`, `mo.on`) only work while the file loads; afterwards other
  goroutines read them without locks.
- A `tool_call` hook that fails blocks the call, and so does a plugin that guards tool calls and
  failed to load: a guard that broke should not let everything through. Load errors are shown in
  the UI when it starts. A `prompt` hook that fails leaves the prompt as it was.
- mo's own command names are refused for plugin commands, and commands dispatch on their first
  word, so `/settings x` is always mo's. A plugin command runs like a turn of the agent.
- Plugin tools whose name another tool already has, `tool_search` included, are left out and
  reported. Names start with a letter or `_`, which every provider accepts. They run without
  asking unless declared with `confirm = true`: the user wrote them.
- A blocked call is shown like any other, with its reason, and the model receives the reason.
- An error a plugin raises reaches the model as its message alone; Lua's stack trace goes to the
  plugin's log. It was noise to the model and cost context.
- Hooks are five events of the main conversation: `prompt`, `tool_call`, `tool_result`, `stream`,
  `turn_end`. Subagents run none: a guard written for the user's conversation should not decide a
  subagent's calls without being asked to. `tool_result` changes what the model reads and what is
  shown alike, so the screen never shows the user something the model did not get.
- `stream` gets the reply gathered, never a call per token: a piece after 300 ms of quiet goes at
  once, the ones within 300 ms of it wait and go together. The agent only appends to a buffer; a
  timer outside the reply's goroutine calls the hook, so a slow hook never slows the reply, and a
  hook may still run after the turn ended.
- `mo.send` reaches the model as a peer's message does: a note naming the plugin and saying it is
  not the user, shown with a violet bar, decided by the permission mode (all lets it in, auto has
  the model judge it, the rest ask, with "let in all from this plugin" for the session). The same
  limit of 10 unasked in a row applies, so a hook that sends at every turn's end cannot run the
  model on its own. `wake = false` makes it a note for the next step, starting no turn.
- A plugin's items and dialogs go under their own **Plugins** section of the side panel. Dialogs
  reuse the `ui` tool's nodes and drawing, in a store of their own (`tools.NewPluginUIs`): numbered
  from 1001 so they never mix with the model's, never saved, and what the user does in them goes to
  the plugin's `on_event` through a channel, never to the model. A hidden dialog stays listed until
  the plugin closes it; an error in `on_event` shows under it.

## Loop guard

- **A tool loop is the same call with the same result**, not the same call alone. Only a call
  whose arguments and output both match earlier ones counts. The arguments are read in one form
  (keys sorted, empty or zero ones left out, a path cleaned); the output is compared to the
  letter, so a time or a duration in it is a result that moved: a false negative costs steps, a
  false positive stops work that was going well. Only the last results alike count: a call that
  gave new results and then stays the same is a loop, one that keeps changing is a look at some
  state. Polling a background job (`bash` with a job id) is never stopped: a job that shows
  nothing new is waited for, not looped on; a model that only polls ends at the steps.
- **A different call that may change something ends the count**: running the tests again after an
  edit is progress even when they fail the same way. What may change something is not a fixed
  list but what the registry says (`Changes` for git, memory and bash by their action; read, ls,
  grep, web_fetch and the search tools never; any other tool does). Such a call ends the count unless
  it is itself written over and over in the window with the same results, which is how cycles
  are told from progress: A, B, A, B or A, B, C, D, A, B, C, D are loops; A, B, A with A's
  result changing is not. A cycle is caught once its calls were each written twice.
- **A shell command may be run `repeats` + 2 times** with the same result (5 by default): it is
  how the model often looks at something that moves outside, which a loop cannot be told from.
- **Errors are no exception, and no other loop**: the same error from another call or another
  tool is not a loop; only the same call with the same result is. A model retrying an edit with an
  `old` that is never found is left to the steps.
- **Only the current turn counts.** The look-back stops at the user's last prompt: when the user
  asks to run something again, that is not the model looping. `replies` bounds it further, so a
  long turn that comes back to the same file much later is not punished.
- **A stream loop is the end of one stream, text or reasoning, that is one piece written again
  and again**, as far as it can be seen: the last 8 bytes are looked up where they were written
  before, as compressors do, and the distance to each is a period; the end is a loop when it holds
  the same piece over it. Only the stream of one reply is looked at (up to 1 MB), never an earlier
  reply. A piece with at least 8 different letters is a loop after `stream_repeats` copies, of any
  length. A poorer one, such as `a`, `Wait, ` or `0, `, is text that legitimate output repeats
  too, rules, borders, zeros, base64, so it needs 1000 characters in a row: `aaaa…` is caught,
  a rule of 80 columns is not. The piece is quoted from where its run of copies begins, the way it
  reads. Scattered repeats are not loops: the same words in several places, or in several replies,
  are what a model that works through a batch writes. Up to 4096 earlier places are tried for each
  delta; a reply of 270 KB made of lines that all end alike costs about 45 µs a delta, usual text
  a few.
- **A cut reply is dropped whole** and the model gets a user message, prefixed `[mo loop guard]`,
  quoting what it repeated. A system message is not used: Anthropic has no system messages mid
  conversation and several llama.cpp chat templates reject one that is not first. When the last
  message is already the user's, the note is appended to it, since some templates also refuse
  two user messages in a row; after tool results it goes as its own user message, the same shape
  as a prompt sent after a cancel.
- **The main agent has a step limit too**, `loop.steps` replies a turn (300; 0 for none), as the
  subagents have `agents.max_steps`: a model that changes its arguments each time is no exact
  loop and would run for ever. The turn stops with the step limit error and goes on when the user
  does. The window is 30 replies, the one being answered among them, so a cycle of up to 10 or so
  is seen.
- A compaction starts the count again, since the model no longer holds what it read and reading it
  again is no loop; the summary compaction itself is cut when it repeats. Jobs that end do not reset the loops told: only the user does.
- **`warnings` loops are told to the model per turn, the next one stops the turn** with
  `ErrLooping`, so a model that cannot get out does not burn the context. Every pending tool call
  still gets a result, as after a cancel.
- A loop note is never taken for the user's prompt: dropping and compacting look for the turn
  start past them.
- The project file may tune or turn off the guard: at worst it costs tokens, nothing leaves the
  machine.
- In one-shot mode the cut text is already on stdout; mo only adds a line break and says so on
  stderr. The TUI clears it, since streamed text is only drawn live until the reply ends.
- Ceiling: identical rows of code, five in a row, shown in a reply are cut too; `stream_repeats`
  raises the bar. A user who asks for repeated text on purpose needs it raised or the guard off.
- Ceiling: near repeats only by the rules above. A model that loops with a changing counter or
  reworded sentences is not caught by the stream guard (only by the steps); fuzzy matching would be
  the way out, at the price of false positives. Titles and permission judgements are short and
  have a timeout, so they have no guard.

## The fetch tool is web_fetch

- `fetch` was named so by what it does, but a model that sees a tool called `fetch` among others does
  not tie it to opening a page, and with the tools in compact mode the name is nearly all it has;
  `web_fetch` pairs with `web_search`, the way the other agents and the MCP fetch servers name it.
  The description stays as it was.
- The old name keeps working, since a rule or a list written with it would stop applying
  without a word, a `deny` one worst: configuration (`confirm`, `disabled`, `always_loaded`, the
  maps `modes` and `descriptions`) reads `fetch` as `web_fetch` when it loads; `Registry.find`,
  `tool_call` and the call that conversations saved with the old name make are read the same; the
  permission rules are checked against `web_fetch <url>` and against `fetch <url>`, deny rules
  first, and a regular expression on `fetch` too. What the model is told, and what new rules and
  the approval say, is `web_fetch`.
- A query word like "a" or "to" counts for nothing in `tool_search`: it is inside half the names.

## Conversations

- One JSON file per conversation, the whole history in it, rewritten after each turn: a turn adds
  little next to what a model reads, and one file per conversation needs no index to keep in step.
  Files are 0600 in a 0700 folder; they hold everything said and every file read.
- Conversations belong to the folder they ran in; `/resume` lists only those of the working
  directory, so a fix in one project does not show up in another.
- The transcript is drawn again from the history on resume and rewind instead of being saved: it
  depends on the width and theme, and mo's notes to the model are left out of it.
- Going back is a fork, never an edit in place: the new branch gets a new id once its first turn
  starts, and names the conversation it came from. Nothing is saved until then, so going back and
  changing one's mind loses nothing.
- Conversations are deleted only when asked: `/delete`, ✕ in `/resume`, or `/clean <date or age>`,
  each after a confirmation. Deleting stops the jobs it runs and removes its output folder.
- Going back does not restore files. `write` and `edit` could keep copies, but `bash` changes
  (commits, installs, deletions) cannot be undone that way, and a partial undo would mislead.
- **Cutting the context down to make room keeps what was said**: the agent hands the history as it
  was, whole, to `OnContextCut` just as a summary or a drop replaces it, and the screen saves it
  as the conversation it was (a copy of its own, resumable in `/resume`) and goes on in a new one
  that names it as its parent, titled `compact 1: ` and the old title, numbered after the other cuts
  of the same title. The same for dropping the oldest turns and for `/compact`. It costs a file with
  everything the old one held, which the user deleted by hand before only to get the room back, so
  it is kept until `/delete` or `/clean`.
  The new one shares the old one's command output as a fork does. Nothing is saved under the new
  id until the history that follows the cut arrives (the cut gives a step of its own), so the
  old history is never written to it.
- **Forks are titled `fork 1: ` and the old title** (a fork, or going back to a prompt), compactions
  `compact 1: ` and the old title, never stacked: the prefix and number of the old one are left out.
  The number tells a derivation from the other derivations of the same kind and title in the folder,
  the highest one they carry plus one, read from the saved conversations at each fork, rewind, and
  cut, so two cuts of the same conversation read `compact 1: `, `compact 2: `… and two forks
  `fork 1: `, `fork 2: `…. The prefixes from before the numbers were added, `fork: ` and `compact: `,
  are still read. A title the user gives later, or `/title auto`, replaces it, and then `/resume`
  says `· fork of …` after it as it did before the prefixes, so a renamed one still shows where it
  came from.
- A prompt holding a compaction summary is not offered to go back to: what came before it is in the
  conversation it was cut from.
- Tool calls are one block, started when the call starts and filled when it ends, matched by call
  id from the end, since some servers reuse ids like `call_0` in every reply.

## Notifications

- The terminal's own notification sequences come first (OSC 777 for Ghostty, WezTerm, foot and
  urxvt; OSC 9 for iTerm2; OSC 99 for kitty): they reach the user's desktop over ssh, where
  `notify-send` would run on the remote machine. Inside tmux they are wrapped for passthrough.
- The body comes from the model, so control characters, C1 codes and invalid UTF-8 are removed and
  it is kept to one line: an answer cannot end the sequence early and write its own.
- Only while the terminal is not focused, by default: a notification for what one is watching is
  noise. Focus comes from the terminal's focus reports; a key press also means focus, for
  terminals that do not report it.
- No notification after esc: the user is there.

## Todo

- The list lives in the conversation: `todo` keeps it, an id, a status and an order per item, and
  every action answers with the list in force and how much is done, so the model never drifts from
  it. `set` writes the whole list as before; `add`, `update` and `remove` act on single items by
  id, which long lists need; `list` shows it, `renumber` writes the order as whole numbers.
- Ids are given as items join and never reused; `set` gives every item a new one, so an id from
  before it is refused, never mistaken for another item. `order` sorts the list: a value in the
  middle inserts between; left out, `set` takes the place given and `add` joins at the end.
- `archived` is a soft delete: out of the list the model sees, back with `update`, gone with
  `remove`. The statuses models already know (`pending`, `in_progress`, `completed`) are kept;
  "done" and "doing" are taken too.
- The list is kept per conversation, not read from the history: the panel, the sidebar and the task
  menu all read the list the tool keeps, so what the user sees is what the model has now. A
  conversation saves the list with the session and puts it back on resume, `/new` clears it. A
  subagent's own list is not saved: it is the plan of a run that is over when the run is.
- `context.todo` says when the list goes back to the model, as the history alone may lose it:
  `compact` (the default) puts it in the conversation after a compaction, `turn` sends it at the
  end of every request, and `off` leaves it to `todo list`. Nothing goes when the list is empty or
  all of it is done. With `turn` it is kept out of the history on purpose: the list changes from
  one step to the next, and keeping it would send it once per step and break the cache of what
  came before.
- The tool definition is ~200 more tokens in full mode. `disabled = ["todo"]` takes it back.

## Colours

- mo paints its own background (`render.background`, `#00081a` by default) through the terminal's
  background colour sequence, restored on exit, so it looks the same in any terminal theme.
  Whether the text is drawn for a dark or light screen follows that colour, not the terminal's.
  `terminal` keeps the terminal's background and asks it whether it is dark.
- Inline code and code blocks are on blue, table stripes too; glamour's grey did not sit on a
  blue screen.
- The machine themes, Redline, Coldwire, Neon Requiem and Fallout, put one colour of every strength
  on a night close to black. Each has its dark side written out colour by colour, since that is
  the side tuned by eye; their light sides come from one recipe, `onPaper`, and their code from
  one shape, `machineColors`. A theme sets apart the colours it needs, `uiExtras`; the other
  themes leave them empty and keep what they had.

## Questions and approvals

- The model asks with an `ask` tool: up to 4 questions, each free text or with up to 6 options, one
  or several to pick; the user can always answer in their own words, and an empty answer skips.
- Every call of a reply is checked before any runs, and what needs the user, the calls to approve
  and the questions, is asked at once. The user sees how many there are and in what order, and can
  go between them with tab before the agent goes on.
- The loop guard runs twice: before asking, so a call that repeats earlier replies is never offered
  for approval, and again when each call runs, since a call repeated within the same reply only
  shows as a repeat once the first one has a result.
- The dialog sits above the input, not in the conversation, so it stays in sight however the
  conversation scrolls. It is drawn with backgrounds, not a border, and buttons for the answers.
- "Always this session" answers the other calls to the same tool waiting in the dialog; rules
  added from one call answer the others they cover in every part.
- The command to approve is shown whole, wrapped rather than cut, coloured by chroma's bash lexer
  with mo's own colours (chroma's styles paint their own background), and scrolls with ↑↓ and
  pgup/pgdn past about half the screen. A bash command also lists its parts as the permission
  rules see them: allowed and by which rule, denied, not covered, or writing a file. What is
  approved is what is shown.
- Without a user (mo run once), approvals are denied and the model is told to decide its questions
  itself and say what it assumed.

## Background jobs and the side panel

- Every `bash` call is a job numbered within its conversation, in the foreground or with
  `background: true` in its own session, returning its number at once. Its output goes to
  `sessions/<id>/jobs/<n>.log` as it comes, with its state in `<n>.json`: the first 25 MB, and the
  last 25 MB in a tail file trimmed as it grows, joined after a line saying how much was dropped.
  A conversation keeps 500 MB; past it the output of its oldest ended jobs goes. Not in `/tmp`,
  which is often RAM, and not inside the conversation's JSON, rewritten whole after each turn.
- The model sees only the jobs of the conversation in progress, those of earlier runs too; one
  left running by a mo that is gone is "lost". A fork gets the output before it as hard links.
  An ended job is told to the model of its own conversation only, when that one is in progress.
- A job outlives the turn that started it and survives a settings change; mo kills what is left
  (SIGTERM, then SIGKILL after 3 s) when it exits. mo run once keeps nothing and has no jobs.
- Where the output is kept is a setting: `disk` by default, `memory` for nothing on disk (gone when
  mo exits), `none` for only what the command returned. `output_turns` lets go of the output of
  turns older than the last N, counted in the conversation's prompts so a restart keeps the count.
  The job's state stays, marked as pruned, so its number still says what ran.
- The conversation gets its id when its first turn starts, not when it is first saved, so its
  commands have a folder from the first one.
- Every command shows in the side panel while it runs, its dot red when it blocks the model and
  yellow in the background; once it ends only those run in the background stay there.
- A tool call's dot says what it does: red a command that blocks the model, yellow one in the
  background, green reading a command's output, pink a change, blue a read.
- The live viewer reads the job's file again every 300 ms while it runs, rather than streaming:
  the output is on disk already, and one reader for running and ended jobs keeps it simple. It
  takes the whole screen like settings do, and the agent goes on underneath.
- `bash` in the background with `until` (a regexp) or `wait` (seconds) returns when a line of the
  output matches, the time is up or the command ends, with what it printed: a server's start is
  read in the same call instead of after a blind sleep. One that ended meanwhile is not told
  again later.
- The `git` tool reimplements git (go-git), so it takes no git flags; its description sends what
  it does not do to git in `bash`. Its output is kept short by default: a log is one line a commit,
  about a seventh of `git log`.
- ctrl+b sends a command that blocks the model to the background: the call returns at once with
  what it printed so far, and the job goes on, told when it ends like one started in the background.
- Reading a job's output and help never ask; running and `kill` are checked against the rules, a
  kill as "kill job <n>", which no rule lets through alone.
- When a job ends the model is told with a note holding its last 15 lines: before its next step if
  it is working, appended to the last user-side message so two user messages never follow; and if
  it is idle, in a turn of its own started from the note, so it can react without waiting for the
  user. Also after esc: the user started the job to hear when it ends, and a stop of the model is
  not a stop of the job. A note says why the model goes on; esc again stops it, and nothing is left
  to start it once more. A job killed on purpose is not told as an end.
- The side panel follows what is being done: the conversation, the tasks whole and wrapped, the
  interfaces, and the jobs with their state and time. A section shows only once it has
  something, so an empty one takes no room; with none, one dim line says so. It shows from 110 columns, 36 wide; the conversation is drawn
  at the width left. Narrower, the tasks go back above the input.

## Mouse

- mo takes the mouse for clicks and the wheel, so the terminal no longer selects; mo selects
  instead. A drag picks text within the column it started in, conversation or side panel, shows
  it reversed, and on release copies it through OSC 52 and the desktop's clipboard command when
  there is one. Rows lose their trailing blanks and the indent they share, counted from the line's
  start for a first row picked mid-line, so code pastes as it was. A press and release on the
  same cell is a click.
- Clickable parts are regions recorded as the screen is laid out, from one layout shared by the
  view and the click: nothing can be clicked where it is not drawn.
- huh takes no mouse, so a click on a settings list moves its cursor there and presses enter.
- Buttons underline the key that presses them, in the warning colour, so the mouse teaches the
  keys.
- Beside the side panel, what sits over the input (the dialog, the spinner, the commands that
  match) takes the conversation's width, and the panel runs down to the input. Without the panel
  the tasks sit over the input on the panel's background.

## Recall

- `memory search` searches memories and saved conversations with BM25 and returns ids with a piece of text
  around the match; `read` gives a memory whole, a conversation's turns, or one turn whole. The
  model decides what to look for and what to read, instead of carrying an index it rarely needs.
- A conversation is split at the user's prompts: a turn is the prompt, the answers and the tool
  calls with the start of their results (300 characters when searching, whole when read). mo's own
  notes stay with the turn they belong to; a compaction summary is a turn of its own.
- `scope = here` (default) keeps to this folder's conversations and to this project's and the
  global memories; `all` takes every folder. The conversation in progress is left out: the model
  has it already.
- Conversations are parsed once and kept until their file changes, so a search after the first
  reads only what was saved since.
- No embeddings for now. BM25 is pure Go and finds names, errors and commands well; an embeddings
  endpoint could be added later and the two rankings merged.
- Ids are checked: a memory id must name a scope folder and a memory name, a conversation id is
  refused when it holds a path, so `read` cannot leave the memory or session folder.

## Git

- A `git` tool on go-git, pure Go: it works where the git command is missing, and its reading
  actions (`status`, `diff`, `log`, `show`, `blame`, `branches`, `check`) never ask. The others
  count as file changes: they ask in ask mode. go-git adds about 3.4 MB to the binary, measured.
- go-git merges only by fast-forward, so mo has its own three-way merge: Myers line diffs and a
  diff3 merge. Merge and cherry-pick use it; a cherry-pick is a merge whose base is the picked
  commit's parent, committed with its author and a "cherry picked from" line.
- Conflicts are left in the files as diff3 markers (ours, base, theirs) for the model to resolve
  with `edit`. The state is written as git writes it (`MERGE_HEAD`, `CHERRY_PICK_HEAD`,
  `MERGE_MSG`), so the git command can take over a merge mo left half done, and mo keeps the
  conflicted and written paths beside them.
- `check` lists what is in progress and where markers are left. A marker is the whole sequence,
  `<<<<<<<`, `=======`, `>>>>>>>`, so a markdown heading underlined with `=======` is not one.
  `commit` and `continue` refuse while any changed or conflicted file holds one, naming file and
  line, so the model cannot commit half a resolution.
- Merge, cherry-pick and switch refuse over uncommitted changes to tracked files: a merge could
  write over them, and go-git's checkout keeping changes carries the old branch's index along.
- A file deleted on one side and changed on the other keeps the changed one; a binary changed on
  both keeps ours; both are reported as conflicts. 
- Hooks do not run, and the result of a commit says so.
- `rebase` replays the branch's commits onto the target as picks, each with its author and message,
  and stops at a conflict like a merge: `continue` commits the resolved one and replays the rest,
  `abort` puts the branch back. Merge commits are not rebased. A commit whose changes are already
  there is dropped, as git drops it. The rebase state is mo's own (`MO_REBASE`).
- `fetch`, `pull` and `push` use go-git: an SSH agent or a key without passphrase, or a token from
  `GIT_TOKEN`, `GITHUB_TOKEN`, `GH_TOKEN` or `GITLAB_TOKEN` for HTTPS. go-git does not use git's
  credential helpers, so when it cannot get in and the git command is installed, that runs
  instead. `pull` is a fetch and the three-way merge, so it is not limited to a fast-forward.
- `pull` takes any branch of any remote; without one, the branch the current one tracks
  (`branch.<name>.remote` and `.merge`), else origin and the same name. With `rebase: true` it
  replays the branch's commits on theirs with mo's rebase, stopping at conflicts like any rebase;
  unset, it does what the user's git does: `branch.<name>.rebase`, then `pull.rebase`. Any value
  but false rebases: `merges` and `interactive` have no meaning without a terminal or merge
  commits to keep, so mo replays the commits.
- `push` never forces; a push behind the remote is refused with "pull first". It warns, so it asks
  in every mode but all: it publishes outside the machine.
- go-git's hard reset and checkout delete untracked files, which git never does. mo uses neither:
  `switch`, fast-forwards, `abort`, rebase, stash and `reset hard` reset the index and branch, then
  write back only the tracked files that differ and remove those the target lacks.
- `stash` is stored as git stores it, a commit of the index and one of the working tree on top of
  HEAD at `refs/stash`, with the list in its log, so `git stash list` shows mo's stashes and the
  other way round. Untracked files are left out and left alone. `stash_apply` and `stash_pop` use
  the three-way merge, so a stash applies over new commits; a clash leaves markers and `pop` keeps
  the stash.
- `tag` makes a light tag, or an annotated one with a message. `reset` is soft, mixed or hard;
  hard warns, so it asks in every mode but all, and so does `stash_drop`.
- Every action takes `repo`, relative or absolute, for mo run above the repositories, as in a
  workspace; none is the working directory's. A repository outside the working directory warns, so
  reading one asks too, as reading a file outside does. Outside a repository the error lists those
  2 levels below (not inside a repository, a hidden folder, `node_modules` or `vendor`, 20 at most)
  and says deeper ones are not listed, so a small model knows what to pass. `repos` lists them and
  every repository opened since mo started, however deep; that list lives in memory only.
- go-git ignores the user's `core.excludesFile` and lets a folder pattern such as `!/tmp/keep/`
  bring back the files a `/tmp/keep/*` before it ignored, so ignored files showed as untracked and
  `add` staged them. mo reads the user's ignore file and checks each folder of a path before the
  path itself, as git does, for status and `add` alike.
- The reset behind switch, `reset hard`, stash and merge skips submodules, whose folder the commit's
  file list leaves out: removing it failed halfway, with HEAD and the index on the new branch and
  the files on the old one. Links are written as links. A switch that cannot write its files puts
  HEAD and the files back and says "switch undone".
- `init` makes a repository and its folder, on git's `init.defaultBranch`, else `main`.
- go-git runs `git-upload-pack` for remotes that are folders. Without git installed, mo serves them
  with go-git's own server, which can leave objects out of a fetch that is not a fast-forward, so
  git's is used wherever it is installed. SSH and HTTPS remotes need neither.

## Tool calls that change files

- An opened `write` shows what it wrote and an opened `edit` the diff from old to new, both
  coloured by the file's language; folded they say how many lines were written, added and
  removed. Each diff line is coloured on its own, so a string spanning lines may colour wrong.

## Editing providers and MCP servers

- A provider or an MCP server is filled in like the settings: a list of its fields with their
  values, each opened alone (enter keeps, esc puts the old value back), then Save; Delete asks
  first. A save that does not work says why at the top and keeps what was typed.
- An MCP server picks its type first, a command mo starts or a URL already running, and shows only
  that type's fields; saving drops the other type's, so a server switched from one to the other
  does not keep both.
- The setup screen that runs before mo starts still asks a new provider's fields in one form, built
  from the same entries.
- Yes/no questions take a click too: the first button accepts and the second rejects, as y and n.

## Git renames and credentials

- A merge follows renames on either side: a file gone from its path and the same, or with half its
  lines in common (git's default), at a new one is the same file. Its versions merge into the new
  name, so an edit on one side and a rename on the other merge cleanly. Renamed apart on both
  sides, the content merges into ours and the clash is reported. Pairs beyond 10000 are matched
  only by identical content, and files over 1 MB or binary only that way too.
- HTTPS remotes ask git's credential helpers first, as git does, from the user's config then the
  repository's, a `credential.<url>` section before the general one: `store` is read in Go
  (`~/.git-credentials` or its `--file`), others run as `git-credential-<name> get`, or the
  command a `!` helper names, with git's protocol. Git Credential Manager, libsecret and the macOS
  keychain work that way without git. `cache` needs git's own daemon and is left to it.

## Tool calls as they form

- Providers stream a tool call in pieces, the name then its JSON arguments; those pieces now reach
  the UI as events. A call shows as soon as its tool is named, with a spinner, and what it is about
  to do forms below it: a bash command, or the last 12 lines of a file being written or edited,
  coloured by its language, with how many lines so far. A call through `tool_call` shows the tool
  it stands for. When the call is whole the view gives way to the usual block.
- The arguments are JSON not finished yet, so a field is read as far as it came: the string being
  written is taken without its closing quote, escapes decoded, a cut escape left out.
- The loop guard leaves the pieces of tool calls alone: a file with repeated lines, or a command
  with the same flag again and again, is no loop. A call that never ends is cut off by the token
  limit.
- The spinner says what the agent waits on besides the reply: compacting the conversation, or the
  model judging a command in auto mode.
- While the agent works, the spinner says what it does in a word
  with its colour: reasoning (blue), writing (yellow), reading with a tool (green), changing with
  one (red: write, edit, mkdir, rm, bash, and what the registry counts as a change or a warning),
  compacting (purple), reading the prompt with how far it is (teal, llama-server only), waiting for the model (grey), and your turn when a dialog waits on the user.
  A call is followed only while the model writes it; a call that runs is what the spinner says
  meanwhile; once the model is done writing and its calls wait their turn, it says waiting for
  the tools, not the last call written.
- Images and diagrams start where the text beside them does, two columns in for an answer, four
  for a tool result after its ⎿, and are drawn in the width left. They are lines of placeholder
  cells or colour blocks, so the indent is spaces before each line; a kitty upload at the start of
  the first line takes no room.

## Continue

- An answer stopped with esc stays in the history, marked as stopped there, so the model knows
  what it had said. `/continue` starts a turn without a prompt: stopped before any answer, the
  model answers the prompt waiting.
- `/continue` is invisible to the model: the replies the stop cut in the turn go, those that ran
  calls keeping them and their results, and the model is asked again from there with no note. The
  cut reply is kept as it was until then, so `/continue keep` can still send it marked, with the
  note that tells the model to go on. The mark is a field of the message, `stopped`, never sent,
  rather than the text the reply ends with, which the model could write or a compaction change.
- A stop has three strengths. esc, or `/stop`, cuts the reply being written and lets the calls
  running end with their results; those not started never run and go from the reply. `/stop
  next` lets the whole round end. esc again, `/stop now` or ctrl+c stop everything at once, as esc
  did before: a call cut mid-way leaves its work undone with no word of it to the model, so the
  default never does it. Each esc stops sooner than the stop asked; another stop replaces it and
  `/stop cancel` takes it back unless it stopped already.
- A stop reaches the subagents as the main agent. An `agent` call whose subagents stopped when
  asked is kept without a result, as one cut by a stop at once, so `/continue` runs it as resumed
  and the main agent waits for them again. The team tells the call through a mark in its context,
  since the call itself ends normally.

## While the model works

- A message written while the model works is queued and shown at once; the model reads it at its
  next step, after the tool call running, as a message of the user's. Queued after its last step,
  it starts a turn of its own. Esc gives what was queued back to the input.
- Commands that leave the conversation alone work meanwhile: settings, providers, MCP, help, jobs,
  kill, the side panel, view, plugins, notify. Settings saved then are written to the files at
  once, so reopening the settings shows them and quitting keeps them; the session built from them
  takes over when the turn ends, since a new session cannot replace the agent mid-step. A second
  save meanwhile replaces the waiting session with one built from the files as they now are. Those that change the conversation (clear,
  compact, rewind, fork, resume, continue) ask to wait or stop.
- A stop takes out the tool calls it cut short, not run or stopped running, with their results, as
  if the model had not made them; the calls that ran and the reply's text stay.

## Global and project settings

- `/settings` has two screens, Global and This project, switched with tab or from a row of each
  menu; save writes both files at once. The project screen shows only what a project overrides:
  provider and model, max output tokens, tools, context and prompts, the loop guard. Providers,
  MCP servers, web search, memory, notifications and display are the user's, for every project.
- A setting is overridden when the project file sets it, even to the global value, so a file
  shared by a team keeps it whatever each user's global settings are. The rest follows Global as
  it is edited, also in the same /settings session. "Use the global value" takes the key out.
- The project file lives in `.mo/` so there is room for more project files later. Saving moves an
  old `.mo.toml` there; once `.mo/settings.toml` exists the old file is no longer read. Saving a
  project that sets nothing removes the file, and `.mo/` if it is left empty. Both are protected
  paths for the model's file tools.
- Saving only the global settings never writes the project file, even an untrusted one: it is
  written, and so trusted, only once its screen has been opened.
- The model is written as the top-level `model`, whatever provider it belongs to, and a project's
  per-provider models are folded into it on save.

## Skills, and turning MCP servers off

- A skill is a folder with a SKILL.md, the format other agents use, so `~/.claude/skills` can be
  added to `skills.dirs` and read as is. Only the `name` and `description` keys of the front
  matter are read, with a small reader instead of a YAML library: plain, quoted and block values.
- Skills reach the model through a tool, not the system prompt: the prompt stays the same, and a
  conversation without skills carries nothing about them. `skill` is declared only when at least
  one skill is on; in search mode `skill_list` and `skill_search` come with it. They are declared
  in every tool mode, compact keeps the list in `skill`'s description, and `tool_list` and
  `tool_search` leave them out, as they are not tools to look for.
- `skills.mode` is apart from `tools.mode`: many skills with few tools, or the other way, are
  both common.
- Loading a skill only reads its files, so it never asks. Project skills come with the
  repository like any file the model reads; they cannot run anything by themselves.
- `tools.mcp_disabled` turns a server off without deleting its settings, so a project can drop
  the servers it does not need. Off servers are not started at all, and `/mcp` lists them.
  Turning off is harmless, so any project file may add to `mcp_disabled` and `skills.disabled`;
  only a trusted one may turn on what the user turned off. `skills.dirs` is user-only.

## Effort

- `effort` is one setting for every provider: Anthropic's `output_config.effort` (sent as
  Claude Code sends it, see the second Effort section), `reasoning_effort` to OpenAI-compatible
  servers, sent only when set. It applies to the turns only:
  compaction and the auto-mode judge keep the model's default.
- A project may set it like the model, so a large repository can think harder than a script.

## Prompt progress

- llama-server streams how far it is in reading the prompt when asked with `return_progress`; mo
  asks only a server whose `/props` answers with a context size, as only llama-server has it and
  OpenAI rejects fields it does not know. The state says `prompt` and the share read, counting
  only what was not cached, since the cached part costs no time: `prompt 42% · 3.1k/7.4k · 1.0k
  cached`. Other servers say nothing while they read, so the state stays `waiting`.

## Instructions files

- `AGENTS.md`, the name most agents share, and `AGENT.md` are read by default; the list is a
  setting, so `CLAUDE.md` is one line away. The user's file comes first, then the repository's from
  its root down to the working folder: the most specific instructions are read last. Outside a
  repository only the working folder is read, so mo run from a subfolder of home does not pick up
  files above it. A file is read whole, however long: the user wrote it to be followed; a link to a file
  already read is skipped.

## Modes per tool, per skill and per MCP server

- Every tool, skill and MCP server can have its own mode over the default: full, compact or
  search; a server also group. The search tools are declared as soon as a tool is not in full
  mode: one left to search must be found, and one in compact mode is declared without what it does,
  so tool_search gives that too, and with LoadDeclare a compact tool found is declared whole from
  then on. tool_list names only the tools not declared, so none is listed twice. Skills likewise:
  skill_search comes with any skill in compact or search mode.
- group shows an MCP server as one entry, named with its tool count in tool_search's
  description; tool_search with the server's name gives all its tools, more words filter them. A
  server with many tools costs a line until the model needs it.
- A project overrides each mode on its own, under keys like `tools.modes.git`, so the rest follows
  the global settings.

## Status line and side panel

- The status line is drawn as powerline segments, each on a mid-dark background with an arrow of
  that colour into the next: the mode, shaded from its own colour, provider › model, the context,
  the speeds; the branch and the folder end it from the right. Powerline arrows need a Nerd Font,
  so `render.status = "plain"` joins the parts with │ instead.
- The branch shows always, master too, after a segment of its own counting the changes by kind
  in their colours: added, modified, deleted, renamed, untracked, in conflict, or a check when
  clean. They are Nerd Font's Material file icons (a file with a plus, a pencil, a minus…), or with `render.icons = "text"` the characters
  `+ ~ - » ? ! ✓`, which also leaves the branch icon out. They are read with the branch off the UI goroutine at start, after each tool and turn
  and on focus, one read at a time, since a status can take long in a large repository. A click
  on the branch lists the files. The counts go before the branch and the folder when room is short.
- When room is short the ⇧tab hint goes first, then the provider, first shortened to its letter,
  then the speeds, the tokens, and the bar last, which shrinks to one cell in eighths (▁ to █).
  The branch and the folder go only when nothing else is left, and once they go nothing that went
  before them comes back.
- With the side panel the context and the speeds sit at its bottom whatever is scrolled, without a
  title: a whole bar, the tokens in words and the speeds.
- The panel scrolls with the wheel when its tasks and jobs do not fit, saying how many lines are
  above and below.

## Right clicks and /model

- A right click opens what can be done with what is under it: on the mode, every mode; on a task,
  its states and delete; on a job, its output and how long it ran, refresh and kill. Menus are the
  settings lists, so the keys and the left click work in them too.
- A task changed by the user is told to the model at its next step with the whole list, as ended
  jobs are, without starting a turn.
- `/model`, a click on the model, the Model setting and the provider form list the provider's
  models: an OpenAI-compatible server's `/models`, Anthropic's Models API. The list filters with /,
  and a name it lacks can be typed. A model picked with /model is saved where the model is set: the
  project's file when it sets one, else the user's.

## Gemini's thought signatures

- Gemini 3 models, through the OpenAI-compatible endpoint, send a thought signature with each tool
  call, in `extra_content`, and refuse the next request if it is not sent back with the call. Every
  tool call keeps what its provider sent with it as opaque `Extra`, saved with the conversation,
  and sends it back as it came.

## Errors on narrow terminals

- A line of an error longer than the terminal goes on under itself, indented as far as its text
  starts, or under the value of a JSON `"key":`, so a provider's JSON error stays readable whole.
- An error of more than two lines, or a very long one, is folded to its first line with how many
  lines it has, like a reasoning: ctrl+o or a click opens it whole. A turn that ends with one keeps
  the order: the answer cut short, the error, then mo's notes.

## OAuth sign-in

- A provider can sign in with OAuth 2 instead of a key: the device flow for any terminal, the
  browser with PKCE and a loopback redirect, or client credentials. golang.org/x/oauth2 does the
  protocol; mo keeps the token by provider in `~/.local/share/mo/oauth/`, 0600, and asks for it at
  each request, so a token renewed with its refresh token, or one got with /login while mo runs,
  is used without a restart. A session starts without a token; its first request says to /login.
- A provider with a sign-in counts as one with a key: a project file cannot pick it unless trusted.
- Signing in with another product's OAuth client, as with Codex or Antigravity subscriptions, is
  left for later: it works only by presenting itself as that product.

## The model's context window

- The window is the model's own unless set: mo asks the server each time a session is built, so at
  start and after picking another model. llama-server says it in /props; other OpenAI-compatible
  servers in the model's entry of /models, under the name each uses (context_length,
  context_window, max_model_len, max_context_length); Ollama, the context it loaded the model with,
  else its num_ctx, else the most the model takes, as it cuts at num_ctx; LM Studio, the loaded
  context, else the most; Gemini, its own model API's inputTokenLimit, the key as key= since that
  API takes no bearer key; Anthropic, the Models API's max_input_tokens. When none says, 32768, or
  200000 for Anthropic. Context › Context window overrides it, and the Context section says where
  the window in use came from.
- **The server can change under a running session**, as llama-server restarted by a script with
  another model or another `-c`, which left mo naming the old model and trusting a window the
  server no longer had: past it, a request fails. llama-server is the one that changes, so it is
  asked as each turn starts, which covers a message, `/continue`, queued messages and jobs that
  ended, before a compaction is decided (auto compaction depends on the window), at `/compact`,
  at `/new` and after a failed request. The model it lists, when it is one and not the one
  listed before, becomes the model in use, a name the user chose being kept while the server
  stays; the window is its `/props`, never more than a size set in the settings. Any other
  provider is stable, and while the model writes it is there, so it is asked only when a
  conversation starts, when `/model` opens its list and after a failed request, whose cause may be
  the model: one it no longer
  offers is told once, as a warning in the amber of the warnings and not as a dim note, `warning:` on stderr in one-shot mode (`/model` picks another), and the window is read again where the server says
  it. The list of models is never kept: `/model` asks the provider for it each time it opens,
  after asking what the server has, so the model marked in use is the server's. No timer asks
  anything. A server that does not answer changes nothing. A smaller window is
  what compaction is decided with at once. A router llama-server, which lists several models,
  changes nothing: there the name picks the model.

## Vim keys

- Off by default, `render.keys = "vim"` or `/vim` for the session. It starts writing, as a chat
  does; esc goes to normal mode, where letters move and act instead of typing.
- Normal mode acts on a pane: the input, the conversation or the side panel, moved between with
  ctrl+h/j/k/l as split windows are in vim. Writing is only in the input, so i, a and : go back
  there from anywhere.
- The conversation gets a line cursor of its own: j and k move it and scroll to keep it in view,
  l and h open and fold the block it is on, v selects lines and y copies them as they read.
- In the side panel j and k go from task to task and job to job, a job's two rows being one item,
  and l opens what a right click would. In settings lists l is enter and h is esc, so menus go in
  and out as directories do in a file manager. Text fields keep h and l for typing.
- esc in normal mode does what it did: stop the run, or twice to go back to a prompt. ctrl+c,
  ctrl+b, ctrl+o and the others keep their meaning in every mode.
- Copying and pasting go through the system clipboard, as vim's `+` register: y, yy, dd, x, D and a
  visual d put what they take there, whole lines with a line break after; p and P read it, whole
  lines going below or above. Without a clipboard program p pastes what mo kept itself.
- u undoes one normal-mode edit or a whole insert, as vim does, from snapshots of the input;
  ctrl+r redoes. Counts (3j) are left out.

## Settings menu

- The menu is six groups, not a flat list of sixteen sections: Model, Conversation, Tools, Skills,
  Safety and Interface. A group lists its settings directly, without a level of sections in
  between; titles that would read ambiguously there say what they belong to ("Notify by", "Loop:
  within the last replies"). Only the long lists, as long as the tools or skills there are, open
  on their own: the mode of each tool and skill, the descriptions, the providers, the MCP servers.
- In the tool modes an MCP server is one row opening its own list: its mode, and its tools only
  when the server is not a group, since in a group they are found together and have no mode.
- A group's row shows the values of its first section, the ones most looked for. Esc goes back one
  level at a time: setting, list, group, menu.
- A short field, a choice, yes or no, a line, opens in a box over the middle of the list it came
  from, which stays in view; a click outside the box cancels it. Long text keeps the whole screen.
- The project screen keeps its flat list, short as it is, with each section named with its group.

## Context menus

- A right click opens a small menu over the screen by the pointer, below and to the right of it,
  moved to fit; opened from the keys (l in vim's panel) it is centred. The screen stays as it was
  under it, instead of a settings-like screen taking its place for a choice of three.
- Keys and clicks: ↑↓ or j k move, enter, l or a click take an option, the first letter jumps to
  one, esc, h or a click outside close it; a right click outside opens the menu there instead.
- It is drawn as a layer over the screen with lipgloss's compositor, so nothing under it is
  redrawn or moved.

## Interfaces the model draws

- One tool, `ui`, with create, update and remove: the model never chooses how an interface is
  shown. Its call shows in the conversation as any tool's; the interface itself is listed under
  UIs in the side panel and opens as a dialog over the screen, where it is used, so scrolling
  never loses it and the input is never fought over for the keys. A click outside hides it.
- A tree of five nodes, panel, card, label, button and input, all taking the same style fields,
  laid out by a small flex of our own over lipgloss: no flexbox library fitted without its own
  model. Sizes are in cells, so bars of a chart are panels of a width and a colour.
- Events name what to do: notify, submit, close (the dialog only) or remove (the interface, told
  to the model), or a function of the interface's script; the
  model hears them as notes, as it hears of ended jobs, and an idle model gets a turn of its own.
  Nothing blocks a tool call while the user thinks.
- Scripts are Lua in the plugins' sandbox (`internal/luabox`, shared): base, table, string and
  math only, `string.rep` capped, half a second an event, two to load. They change elements through
  `ui.set`, which checks every field as the tree is checked, and tell the model only when they
  call notify, submit or close: validation as the user types costs no turn. Every handler a tree
  names must be a function of its script, checked when it is created.
- What the user typed, what scripts changed and their `ui.state` are kept with the interface, in
  `sessions/<id>/uis.json`, written after each event and change: resuming a conversation runs
  its scripts again with their state, so interfaces come back as they were left.
- ui's description names the node types as they are written in a tree, nothing more; help's nodes
  topic is a line for each, and each type is a topic of its own, asked by its name, saying what it
  is and how it is used with an example. The detail costs only when asked for, and the whole
  help stays the size it was.
- The dialog an interface opens in takes as little room as it can: its title sits in its top
  edge, with the interface's number and a × that closes it, and the keys in its bottom edge,
  only those its controls take, and only the keys when the words do not fit. A card at the root
  titled as the interface keeps its title, which the edge then leaves out; a card is as wide as
  its title needs. The dialog is as wide as what is inside, which sits in its middle when the
  edges make it wider.
- An opened ui call shows what the model gave, in blocks like a write's: its tree under guides
  (├─ └─), a node to a line with its type, #id, words and other fields coloured as code is, as
  the tool mended it, so what is read is what is drawn; and its script highlighted as Lua. JSON
  of a whole tree is too long to read in a transcript.
- A grid lays its children row by row in columns, each as wide as its widest cell: labels line
  up beside their controls without the model guessing a width for each, and data reads as a
  table. Its children stay a flat list, as every container's, so ids, focus and scripts treat a
  cell as any node; small models' rows of cells (`"rows": [[...], [...]]`) are flattened into
  it, short rows filled. gap parts the columns only; rows sit close, as a table's do.
- An svg node is drawn as a kitty image at the terminal's own resolution where it speaks kitty,
  else in half blocks. Both are text in the dialog's layer: kitty's are placeholders, which keep
  their marks through the compositor, under an id of the node's own; each frame is sent again
  under that id and takes the last one's place, the placeholders the same, so only the last
  frame done is sent. The message that a frame is done is handled before a dialog, popup or
  settings screen takes the messages, so the picture is sent whatever is open. on_click tells
  where it was clicked in the svg's own units, as its viewBox counts them, the picture's fit in
  its cells taken into account; a click in the margin beside it is none, and any node naming an
  event needs an id. A script changes it with ui.set,
  as any field, so a chart or gauge follows a slider without the model. Its frames are drawn away
  from the screen's drawing, which shows the last one done meanwhile: a change while one is drawn
  waits, and the changes between are skipped, only the last drawn; each frame done tells the
  screen. A frame is drawn at four times the cells' pixels and averaged down, so thin lines and
  small text keep their shape, and kept until the svg or the size changes.
- Controls with a value the user picks, select, slider, checkbox, switch and radio, keep it as
  a string as an input does, in the interface's values: one place for what the user did, sent
  whole with submit, kept on resume and read by `ui.value`. A checkbox's is `true` or `false`, a
  slider's a number on its step. A select steps in place (`◂ M ▸`): its arrows go back and on; a
  click on its value, or enter, lists every option in a popup over the interface, scrolled when
  long, so a long list is picked from without stepping through it. Each tells its
  on_change at every change, since unlike typing each change is a choice; clicks know which
  option or arrow was hit through a part of the hit, and a slider takes the place clicked.
- Small models get the tree wrong in the same few ways, so a tree is mended before it is checked
  wherever what was meant is plain: sent as a JSON string, as a list of nodes, a node under its
  type's name (`{"card": {...}}`), common other names for fields and types (`items`, `onClick`,
  `content`; `row`, `column` or `col`, as a type or a direction; `text`, `btn`, `dropdown`, `toggle`,
  `range`, `radio_group`; `choices`, `checked`, `selected`, `minimum`), a control's words in
  `text`, options as objects or as children, values as booleans or numbers, and a missing type the other fields tell (children: panel, or card with a title; placeholder or value: input; on_click or
  label: button; text: label). What cannot be mended is told with a whole example tree, as are
  unknown fields; the description shows that example and says to call help first, whose
  `example` topic has a whole create call with and without a script.
- Scripts read the file system without being asked (`fs.list`, `fs.stat`, `fs.glob`, `fs.read` up
  to 50 MB and `fs.watch`) and change it only with the user's say-so: `fs.write`, `fs.mkdir`,
  `fs.copy`, `fs.move` and `fs.remove` ask. Asking is in two classes, `edit` and `remove`, so a
  script that may fill a folder is not allowed to empty it too; an answer is kept per path and
  class with the interface, in `uis.json`, so each is asked once.
- An operation the user has not decided pauses its script until the answer comes, without a
  deadline of its own: the half second an event takes is the script's working time, given again
  once the answer arrives, since the wait is the user's. Scripts run off the screen's loop, so
  the question is answered with the screen alive and the interface's dialog open, the ask over
  it; the interface takes no click while one waits, and file changes queue for it. Removing or
  replacing the interface cancels what it waits by.
- The question is answered where it comes up, allow or deny, and the interface's menu lists its
  decisions to turn each one around, so the user can decide before anything asks. A denial is
  kept as a denial: the next ask for the path is refused at once and the script hears why. What
  the user answered reaches the model only as the script tells it, never on the answer's own.
- Scripts run commands with `sh.run`, which blocks and gives `{code, out, err}`: what the command
  printed on each stream, kept whole, and its exit code, 124 when it outlived the timeout and was
  killed; the timeout is 30 seconds by default and 10 minutes at most, and the script's
  `{timeout = 60}` option sets it under the cap. A command runs at once when every part of it is
  covered by the interface's rules, written as the agent's command rules are and kept with the
  interface, in `uis.json`; one that does not parse asks as a whole, and a part that writes a file
  or runs code mo cannot read asks every time, as a rule alone never lets it through.
- The question shows the command highlighted and the parts no rule covers, and is answered allow,
  deny, or allow keeping rules to edit, one per line, as the agent's rules are edited. The rules
  stay with the interface, so the commands they cover run without asking from then on; allowing
  without keeping a rule lets this one through only. A denial is kept as the command itself: the
  next run of it is refused at once, without asking, and the script hears why. The wait for the
  answer is the script's working time, given again once the answer arrives and once the command
  has run, so neither a slow answer nor a long command kills it.
- Scripts keep processes running with `proc.start`, for a log followed as it grows or a server
  talked to over stdio: the command runs apart from mo's terminal, its output going to functions
  of the script as it comes. The options name those functions, `on_out`, `on_err` and `on_end`,
  each one of the script's, and the framing the output arrives in: `lines`, each complete line,
  the default for logs, or `chunks`, each read as it came, for a protocol of the script's own.
  The answer is a handle: `p:write` and `p:close_in` give the command its stdin, `p:kill` ends it,
  and `p:wait` waits for its end, as `sh.run` blocks and gives `{code, out, err}`; a
  `{timeout = 30}` wait answers what the command printed so far with `timeout` true when the
  timeout comes first, and the command goes on. The permission is asked as `sh.run` asks it, by
  the interface's rules.
- A process ends when its script is replaced, when its interface is removed however that comes
  about, and when mo itself exits; a handle left behind does not end it, since a script may mean
  to keep a process running past the call that started it. What a process prints is kept as
  `sh.run` keeps it, head and tail, and its events queue as the file changes queue, the oldest
  dropped past 256, the pump giving them to their functions a few at a time. A wait takes the
  process's time, not the event's: the lock is let go while it waits, as for a command, and the
  script gets its deadline again once the wait ends.

## /view

- `/view` is for the user alone: nothing it shows reaches the model. Pictures, SVG and Mermaid are
  drawn in the conversation as before; any other text file opens in the viewer jobs use, with
  chroma's lexer for its name, line numbers, search and copy. Files over 8 MB and binary files are
  refused with a note; a folder is browsed.
- Tab after `/view ` completes paths from the working directory (or `~/`), folders first, hidden
  ones only once a dot is typed; a folder fills in without running, so tab goes down the tree.
- Comments on a file live in mo, by path, until the message they are attached to is sent: the
  file is never written. The model gets them after the message, each with its lines and the first
  of them quoted, so it can find the place even if the file moved on.
- A file is found without its path. `/view @name` offers files by the search `@` uses, and so does
  a word that is no path in the folder (a path that exists is completed as a path, so `mi_` does
  not turn to a search if a file starts so); a word with `*` or `?` is a pattern, `**` across
  folders, matched on the name at any depth when it has no `/`, on the whole path when it has one,
  capitals not mattering. The search ranking lives in `fuzzyFiles`, shared with `@`. One match
  opens at once and several are listed to pick from, as does the highlighted suggestion on enter.
  `/view` with no argument or a folder opens the viewer with the tree of that folder on its left
  (`viewtree.go`): folders first, all of them, hidden ones too, read when a folder opens, not before;
  keys as an editor's (↑↓, → opens a folder or shows a file, ← closes or goes up, enter opens a file
  and moves to it, `/` narrows it to the files of the search, tab between tree and file, `t` shows
  it beside any file and hides it), the mouse too. It is a column of its own: the viewer is drawn at
  the width left and the two are put side by side, so what the viewer does with its width (cursor,
  comments, search, wrapping of the footer) is unchanged. Without a file the viewer is a
  placeholder, a state of its own so the keys of a job (kill, background) do nothing on it. Below 60
  columns the tree is not drawn, kept as it is, and opening it from nothing lists the folder to
  pick from, as `/view` did before the tree. A picture picked in the tree is not drawn there: it
  says to use `/view` on it.
- The tree has icons (`treeicons.go`) by what `render.icons` says: `nerd` (default) Font Awesome's for
  folders (closed, open) and generic files, Seti's and Devicons' for some twenty languages and
  kinds, each in the colour of its language; `emoji`, for terminals with no Nerd Font, which
  have colours of their own, wide, so a row is measured by its width, not its characters; `text`,
  none: ▸ ▾ and a / after a folder. A file is of a kind by its name (extension, or whole name:
  Dockerfile, Makefile, .gitignore, lock files); one that is of none known has the generic icon. The
  status line has no emoji for its marks, so with `emoji` it draws plain ones.
- The viewer colours a file as the code blocks are: only the lines in view, from chunks recognised
  and kept (see the colouring of code in pieces), so a file of 8 MB opens at once; it used to colour it
  all, which took seconds.
- `@` searches an index of the working directory's files, read again after 15 s, hidden folders
  and those of dependencies and builds left out: names that start with what was typed come
  first, then names and paths that hold it, then paths holding its letters in order.

## Effort

- Most providers do not say which efforts a model takes, and finding out would cost a request.
  So: llama-server's chat template is read from /props (free, mo reads /props already); the
  families whose levels are known have them in a table; any other is offered every level, with a
  note that the provider does not say.
- A request an effort is refused for (400 naming the effort, reasoning or thinking) is sent once
  more without it, and the model is remembered as taking none for the run: no turn is lost to an
  effort a server does not know.
- Anthropic's effort follows Claude Code (read from its 2.1.303 bundle and its requests): a table
  of the models it knows gives their levels and default. With no effort set the default is sent,
  as Claude Code always sends one; a level the model lacks is sent as `high`; a model without
  effort gets none, so no request is lost to a 400. A model not in the table gets what is set.
- The same table gives Claude Code's `max_tokens` and thinking: `adaptive` with `display:
  summarized` (so the reasoning is shown), or `enabled` with a budget of `max_tokens - 1`. Titles
  and the auto-mode judge go without thinking. Thinking blocks are kept in the message, signature
  and all, and sent back unchanged; a 400 about them sends the request again without any, as
  compaction and dropped turns change what came before them.
- On llama-server `none` turns thinking off through `chat_template_kwargs.enable_thinking`, which
  Qwen3 and the like read; a level goes there too, as `reasoning_effort`, for gpt-oss.

## Selecting with the mouse

- A selection started in the conversation counts its rows in the conversation's lines, not the
  screen's, so it holds while the conversation scrolls, and copies from the whole conversation,
  not only what is on screen. Dragged to the conversation's top or bottom, it scrolls a line at
  a time; terminals send no motion while the mouse is held still, so a tick goes on scrolling
  every 50 ms until the mouse leaves the edge or the button is let go. Selections in the side
  panel or the input stay in screen rows: nothing scrolls under them.

## Permission mode

- The mode picked with shift+tab, a click or its menu is kept as the one to start in, until
  another is picked: written where the user settings had it, the rules for this project when they
  set one, else for every project; project files cannot set it. It is written once the switching
  has stopped for a moment, so cycling through the modes writes the settings once, and without
  rebuilding the session.

## Calls run as they are written

- With `tools.calls = "streamed"`, the default, each call of a reply runs as soon as it is whole,
  while the model goes on writing: a call is whole when the next one starts or the reply ends,
  and its arguments are JSON. What a call needs from the user is asked at once, joining the
  dialog when it is open; each ask is answered on its own as soon as all its parts are. The calls
  still run one at a time and in order: one waits for the answer to its own ask and for the calls
  before it. A call whose arguments are not JSON when the next starts holds it and those after it
  until the reply ends, when they run as written.
- One goroutine prepares, asks and decides every call, so the agent's state is touched there
  alone; the tool itself runs on another, so asks of later calls go on while one runs. With
  nobody to ask, as when mo runs once, or with `reply`, the calls run once the reply ends, asked
  together, as before.
- The loop guard sees the calls the reply already ran, with their results, as when they run once
  it ends, though the reply is not in the history yet. The history only changes once the
  calls' goroutine is done, since that goroutine reads it.
- What the reply wrote before its first call shows before the call runs, once, whether the first
  call or the end of the reply comes first; the end shows only the rest.
- A reply that breaks off after calls ran, by an error, a stop or the loop guard, keeps them with
  their results and the text it had: they changed things, and the model must know. Such a
  reply is not sent again, as a reply that failed before running anything may be.
- The system prompt says the calls of a reply run one after another, in order, so a model can
  chain calls that depend on each other in one reply. An edit's result names the lines it changed
  as the file is after it, so it can be checked without reading the whole file again.

## Context and speeds as a reply is written

- While a reply streams, the context and speeds are counted from it, marked ~, until the
  server's exact ones come as it ends: the context is the prompt as llama-server counts it while
  reading it, or what was used before, and what the reply wrote; the generation speed is the
  tokens from its first piece to its last over that time; the prompt's speed, what was read past
  the cache over the time since reading began. A piece of the stream is a token for most
  servers, and four characters one for those that send more at once, whichever is more.

## Permissions: parts of a command

- A shell's -c script written out, as bash -c '...' or sh -ec "...", is split into its own commands:
  the shell runs just that, so it is no part of its own. One whose script is not written out,
  expanded from a variable or a substitution, stays a part, as one that writes a file or sets
  variables before it, since those change what runs.
- A part holding commands of its own, in $(...), backquotes or <(...), shows them as $(…) when it
  is long or spans lines, as an assignment SESS=$(curl ... | grep ... | awk ...): those commands
  are parts of their own, checked alone. Its rules see it the same way.
- The dialog scrolls a call's command and its parts as one, so every part can be read; nothing is
  left out as "+N more".
- The context bar's look is a setting, render.bar, the shapes ▰▱ by default. Shapes such as these,
  circles and squares come from whatever font has them, wider or narrower than a cell where the
  terminal's own lacks them; box drawing, block elements and braille are drawn by most terminals
  themselves a cell wide. Braille, half-circles and half-squares fill two steps a cell: braille's
  top and bottom dots outline the bar, its middle ones fill it a column at a time. Circles and
  squares come whole too, as the half ones look different from font to font. The settings show
  each at 65%, in the bar's own colours, since some fill with the mark they leave empty.

## Pasting into settings

- ctrl+v and ctrl+shift+v in a settings field read the clipboard once, in mo, the field's own
  reading on ctrl+v left out; a paste of the same text the terminal sends within a second, as one
  that pastes on those keys besides reporting them, is dropped. A terminal that pastes nothing on
  them still gets mo's paste, and one that only pastes still pastes once.

## Testing an MCP server

- Test connection in a server's editor builds the server from what the editor holds, through the
  same checks and `${NAME}` expansion as saving, and connects to it apart from the session's
  servers: it lists the tools, closes the session and stops the process group a command started.
  It runs in the background; the result shows in the editor, or the next time it opens if the user
  has moved to a field meanwhile. Nothing is saved, so a server can be tried before it is.
- The lists of names to turn off (MCP servers, tools) are two lines taller than their names: with
  one, the section's crumb over the field took a line and the last name was hidden, so two servers
  showed one and three showed two.

## Turning MCP servers on and off from /mcp

- A server opened from `/mcp` shows On and Tool mode beside its fields, so it is switched and its
  tools' mode set where it is edited. They are saved, not only for the session, to the user file;
  a trusted project that sets `tools.mcp_disabled`, or that server's mode, gets the change too, as
  otherwise it would hide it. From the settings menu the editor leaves them out: Tools has them,
  and two drafts of the same list would overwrite each other.
- Saving connects only what changed: `mcphub.Reconnect` keeps the connections of servers whose
  settings are the same and that answered, shared by the old and the new hub; `CloseExcept` closes
  only what the other does not share, both when the new session takes over and when it is thrown
  away.

## Esc and the suggestions

- Esc with the suggestions open closes them and does nothing else, so closing the list while the
  model works does not stop it; the next esc does. They stay closed until the input changes.

## Reading binary and very big files

- `read` decides from a stat and the first 8 KB, before reading anything else: before, it read the
  whole file and only then looked, so a log of gigabytes was held in memory to show 2000 lines.
- Binary: a NUL byte, or more than a tenth of the sample control characters (tab, new lines, form
  feed and ESC, for coloured logs, are text) or invalid UTF-8. The error names the kind
  `http.DetectContentType` sees. A UTF-16 file, by its byte order mark, is decoded instead.
- Size: over `tools.read_max_size` (`"10MB"`, sizes as 10MB, 512KB, 1.5GB or bytes, `"0"` no limit),
  a read without view fields is refused, saying the size and how to read a part. With them, the file
  goes line by line through the same picker `View.Apply` uses, so the output is the same as for a
  small file: a negative offset reads it twice, first to count; a line holds at most 1 MB besides
  what is shown, which is as far as a match looks into a longer one. Esc stops a long read.
- Images skip all of it: they are seen from their header, whatever their size.
- `grep` used to skip, without a word, every file over 2 MB, and read the rest whole. It now tells
  binary files by the same first 8 KB as `read` and goes through the others a line at a time with
  the same reader, so a log of 30 GB is searched without being held: the lines before a match are
  kept only as many as `context` asks, `show: files` stops a file at its first match, the lines
  shown stop at 20000 matches (after the last one's context) and a count goes to the end. A FIFO
  is still told by a stat before opening it, which would wait for a writer.

## Queued messages

- A message sent while the model works used to go into the conversation at once, above the reply
  being written: a reply or a command's output taller than the screen hid it, and it stayed before
  the reply it came during. It now waits over the status line, a line each, and goes into the
  conversation when the agent hands it to the model (`Hooks.OnQueued`), after what the model did
  before reading it.
- Settings saved during a turn build a new agent; what was queued moves to it with the
  conversation, where before it was lost.
- **Messages queued together reach the model as one**, a blank line between them: each used to
  be a message of the user's of its own, two or more in a row, which some chat templates refuse
  (Gemma's and Mistral's alternate roles). It goes at the end of the last message when that is the
  user's prompt, before it when it is a note of mo's (so the message still begins with what the
  user wrote and is taken for the prompt), else as a message of its own. The list over the status
  line shows them as one entry, each message starting with a bubble on a new line (Nerd Font's, 💬 as emoji, » in text, as render.icons says), an amber edge down the left, and the
  conversation draws them as one message when the model reads them. The entry has its own warm
  shade, not the user's panel's nor the chat's, and a last line, `⧗ queued · N · … +M lines ·
  ↑ edit`.
- **The queue wraps inside the main panel**, not the screen: it used to be one line cut at the
  screen's width, which ran under the side panel when that was open. Each message takes the lines
  it needs, up to eight, then `… +M lines` in the last line.
- **ctrl+s sends now.** The model reads a queued message at its next step; ctrl+s stops it where
  it is (as esc does) and runs the queue as a turn of its own, what is typed going with it. The
  stop that follows does not give the queue back to the input, as an esc's does (`sendingNow`).
  It does nothing with the model idle or with nothing queued or typed. The queue's last line
  names the key, shortened when the panel is narrow.
- **Up with nothing typed brings all that is queued back to the input**, joined as the model
  would read them, to edit and send again; the model is not stopped, unlike esc. It takes the
  queue as the agent's lock allows, so a message the model already read cannot come back, and up
  then goes through the history as always. **ctrl+x clears what is typed**, also while the model
  works; it is the key that removes in the other lists of mo.

## Drawing a long conversation

- The conversation was a bubbles viewport given the whole transcript at every frame: it split it
  into lines and measured the width of every one, so each keystroke and each piece of a reply
  cost time in proportion to the conversation, about 25 ms at 10000 lines.
- It is now a pane of mo's own: each frame it counts the lines of every block, which is a byte
  search, and puts together, marks for vim and measures only the lines in view. The same frame
  takes about 1 ms at 10000 lines and 4 ms at 100000. Clicks find their block by a binary search
  over where the blocks start, not by a map of every line; the whole text is still joined, but only
  on demand, to copy a selection or for vim's copy.

## Subagents

- Off by default, and set in the user file only: a project could otherwise start agents on a paid
  model. `internal/team` runs them; the tools only know the `Subagents` interface, so the tools
  package does not depend on the agent.
- Each run is an `agent.Agent` of its own, made by a builder `cmd/mo` gives the team at every session
  build: the main agent's model or `agents.model`, its tool options and policy, and its system prompt
  with what the subagent is. It has no title tool, interfaces or jobs, which belong to the
  conversation (a subagent taking the jobs' ended notes would steal them from the main agent).
- Several in one call, not one call each: the calls of a reply run one after another, so tasks given
  together in `tasks` are what work at once.
- Places: `max_parallel` counts the subagents working. One waiting in `run`, `send` or `wait` for its
  own gives its place up and takes one again after, so with one place and many levels the tree still
  goes on. The main agent holds none.
- Depth: a subagent gets the agent tool only above `agents.depth`; the team checks it again, and
  that an agent only reaches the subagents under it.
- What a subagent did is read from snapshots its own goroutine takes (at each usage report, each
  call's end and the run's end, plus the message it starts from), never from its agent's history
  while it runs, which would race.
- Stopped or out of steps, the report says how far it got and how to go on; `send` gives it back its
  history. Saved with the conversation as `agents`; restored, those that were working are stopped and
  their agents are made again when sent a message.
- What it asks goes to the same dialog, the interaction carrying who asks; its state is asking
  meanwhile, for the panel to come.
- A run is not over when the model stops: a message queued during its last step is read, and the
  subagents it started in the background are waited for (its place given up meanwhile) and heard,
  before it reports; otherwise both would be lost. A report waited for when its waiter is stopped
  first lets those stopped with it end, for a few seconds, so it says they stopped, not that they work.
- In the panel, the tree is always open; signs tell waiting (clocks) from failing (`⚠`) without
  colour, and a parent's clock turns yellow, with a count, when one under it waits for the user, so
  a question deep in the tree is seen from the top.
- A subagent's view is drawn from its history with the same replay as a resumed conversation, again
  only when it has more messages or the width changed, plus the reply it is writing, which its hooks
  keep and tell a few times a second. Esc there stops that subagent: esc always stops what is in
  front; ctrl+x closes, also while a question is open, which then stays in the main view.
- Talking to a subagent from its view starts it without a waiter and without telling its parent:
  it is the user's talk with it, which its parent reads in its log if it wants.
- The agent tool follows the others with actions: a short description that points to
  `{"action":"help"}`, a line per action there, the view left to the system prompt. With
  `tools.mode = "compact"` the description does not reach the model at all, so help is where it
  learns the actions.
- What the user does with a subagent from its view reaches its parent only if the subagent says
  so, with `tell_parent`, which only subagents have: the user did not want the parent woken for
  every word, and the subagent knows what matters. A note waits for its parent's next step; the
  main agent, idle, is woken for it, as for a background subagent that ended, and so is a parent
  subagent that ended, failed or was stopped, stopped by the user too: what a subagent tells is meant
  to matter. Nobody waits for that run; it goes up the tree only as far as each level tells its own.

## Drawing the reply less often

- Every piece of a reply was a message, and every message a frame: tens a second from a fast local
  model, each drawn by the terminal, on the same GPU as the model. `render.reply_refresh` holds the
  pieces the model writes (text, reasoning, the calls it forms) in the bridge and sends them as one
  message every `reply_every_ms`, or every `reply_every_tokens` and at least once a second; `live`,
  the default, sends each as before.
- Only the reply waits. Every other hook of the agent (a call starting or ending, a question or an
  approval, usage, notices, the end of a reply or of the run) first sends what is held, so it is drawn
  at once and after the text that came before it; the order is kept by one lock that both the hooks
  and the timer send under, never taken on the UI's goroutine.
- A batch is drawn as its pieces would be, each with the time it came, so the live speeds stay true.

## An instruction for one compaction

- `/compact <instruction>` adds the user's instruction under the summary's system prompt, which
  stays as it is, as "The user added the following instruction:", for that compaction only: to
  say what to keep, or anything else. Without one the request is the same as before, the line too
  left out; there is no setting for it, as compact_prompt already changes every summary.
- A subagent's view was a screen of its own, plainer than the main one. It is now the main screen's
  own layout drawn from a copy of the model with the subagent's in place of the main agent's: its
  blocks, the reply it writes, the calls of its reply in progress (which the team keeps as they start
  and end, since its history holds a reply only once all its calls are answered), its usage, window,
  model and tasks, its input; the panel lists only those under it and the input offers no commands.
  What the user does there goes back to the view: the input, where it is scrolled, its folds.

## Continuing as if nothing had stopped

- Saving: a turn used to be saved only at its end, so a crash, or exiting while the model worked,
  lost all of it. The agent now gives a copy of its history after each reply and each round of
  results (`Hooks.OnStep`, on its own goroutine, as reading its history from the UI would race);
  the UI saves the latest a second apart at most, saves one at a time per conversation with older
  ones dropped, and saves once more on exit, after stopping the agent and the subagents and giving
  them a moment to end.
- A call of a resumable tool (`agent`) that a stop cuts is kept in the history without its result.
  `/continue` runs it again as resumed (`tools.WithResume`, the call's id in its context): the team
  finds the subagents that call started (`startedBy`, saved) and runs the stopped ones on with their
  own `Continue`, which resumes their own cut calls the same way, then waits for their reports. The
  model is not told: for it the call went on. Subagents started in the background go on when they
  stopped because everything did (`interrupted`), not when stopped on their own.
- A new prompt, or anything but `/continue`, answers a cut call as stopped. A call without a result
  that is not resumable, as one a crash left between a reply and its results, is answered as
  interrupted and never run again unasked.
- The live speeds (`~pp`, `~tg`) were taken again at every frame, and the spinner draws ten a
  second. They now follow the reply's pace too: kept as last shown until the interval passes, or so
  many more pieces came (a second at most); `live` takes them every frame, and once the reply ends
  the final ones show at once.

## Compacting between turns, and estimating sizes

- A compaction kept the turn in progress whole when it took under 30% of the window, so the model
  does not lose the thread of what it is doing. `/compact` runs between turns, where that turn is
  the last one done: it was kept whole, tool outputs and all, and little was freed. `/compact` now
  sums everything up and leaves only the summary, without the note to go on with a request; the
  compaction mo does on its own, mid-turn, keeps the rule.
- Sizes not counted by the provider (what came after its last count, everything right after a
  compaction) were estimated at four bytes a token. Logs, addresses, hex and JSON take far fewer, so
  "compacted to 35k" could be 60k. The bytes a token takes are now measured from each count: what
  the request sent (system prompt, tools, history) over the tokens counted, between 1 and 8 bytes,
  else the count is taken for a partial one and not used.
- After a compaction the provider's prompt cache no longer matches, so the next request is read
  whole: compacting a local model's conversation costs one full read, worth it only when it frees
  much.

## Calls that wait their turn

- The calls of a reply run one at a time, in order. A call written whole while an earlier one ran was
  shown nowhere: the forming view was cleared when the reply's text was drawn, which, with calls
  run as they are written, happens as the first starts, and the call had no block until it ran.
  A long first call hid the rest until it ended. The forming calls now stay in view until they run;
  while another runs, they say they wait for it instead of turning. Those of the next reply start a
  new list, as all of the last ran before it.

## Round signs of how things stand

- Calls, jobs and subagents share one set of signs, round where it reads well, their colours as
  before (a call's says what it does): a bubble breathing `· ∘ ○ ∘` while a call is written, `◌`
  waiting its turn, an arc turning on the corners `◜◝◞◟` while it runs, `⊙ ◎` beating while it
  waits for the user, `●` done, `✗` when it failed, `⊘` stopped, cancelled or denied. The round
  crosses were tried and left: a Nerd Font's filled one is too big, the others depend on the font.
- The model's reasoning, while it comes, has a spark fading in and out, `✦ ✧ ⊹ · ⊹ ✧`, before
  "thinking…". They were picked from a script that showed the choices animated side by side.
- A call's block is drawn once; while it runs its sign is a place that the conversation's window,
  and what is copied, fill with the arc as it turns at that moment, so a running call turns
  without its block being drawn again.
- Only the calls the open dialog asks about beat; the others of the reply wait dotted.
- Each animation has its own time between frames, in `[render]` and `/settings › Interface ›
  Animations` (20 ms at least). Every sign takes its frame from the time, so they turn at their own
  pace whatever draws the screen; the spinner's ticks, which draw it again while something moves,
  come as often as the quickest needs. The status line's spinner is drawn the same way, its frames
  those of bubbles' MiniDot.

## The screen's settings apply at once

- Settings saved while the model works build a new session that waits for the turn's end, as
  swapping the agent mid-reply would pull it from under its feet. What is the screen's alone,
  `[render]` and `[notify]` (images, background, side panel, keys, status line, icons, bar, the
  reply's refresh, the animations, notifications), does not touch the agent: it is copied into the
  session in use and applied at once, by the same `applyUI` an idle save uses. The images setting
  was read only at start before, so changing it did nothing until mo restarted.

## Clearing llama-server's cache

- `/cache clear` erases what llama-server holds in every slot (`GET /slots`, then `POST
  /slots/N?action=erase` for each), for measures that do not depend on what was cached before. It
  checks it is llama-server through `/props` first, sends the provider's headers, and says to start
  llama-server with `--slots` when it does not list them. Ollama and LM Studio have nothing
  alike short of unloading the model (`ollama stop`, `lms unload`), which it names instead.

## What the status line says a tool does

- Calls said "reading" or "changing" and the tool's name, and bash, which mo cannot tell, nearly
  always "changing", even for a scan that changes nothing. Each tool now has its verb and says on
  what: `reading`, `scanning` (grep), `searching` (the web), `listing`, `writing`, `editing`, `removing`, `creating`,
  `fetching`, `remembering`, `planning`, `delegating`, `drawing` with the file, pattern, folder,
  URL, query or subagent; `versioning` with git's action; `calling server › tool` for MCP. The colour still
  says whether it reads or changes. The model's own reply is `talking`.
- `bash` is `running` with the programs it runs: once each however often, without their
  arguments or subcommands, all of them, the trivial ones (`cd`, `echo`, `sleep`…) too, the first
  three and how many more, as `running · cd, go, tail` or `running · docker`. A program that only
  runs another says nothing of what the command does, so it is named with the command it runs in
  parentheses, as many levels as there are: `sudo(ls)`, `timeout(curl)`, `sudo(timeout(curl))`;
  with none after it, its name alone. They are `sudo`, `doas`, `runuser`, `nice`, `timeout`,
  `nohup`, `env`, `xargs`, `watch`, `parallel`, `ssh`, `strace` and the like, and the ones that need
  a subcommand to run one, `docker exec`, `docker run`, `kubectl exec`, `uv run`, `poetry run`,
  `npx`, `pnpm exec`, `bundle exec`, shown with it: `docker exec(ls)`. `docker build` or `kubectl
  get` run nothing, so they are `docker` and `kubectl`. The table is in `internal/tui/state.go`:
  their flags, and the arguments of their own such as timeout's duration or ssh's host, are skipped
  to find the command, and so are the `VAR=value` words before it. What is inside `$(…)` or
  backquotes is a program of its own, named apart (`echo $(git rev-parse HEAD)` is `echo, git`);
  a wrapper whose command is one, `sudo $(which docker)`, is its name alone, and `command -v`
  only looks a program up, so it is `command`.

## /git and !command

- `/git show` and `/git compare` open the changes in the viewer: a tree with only the changed
  files (new green, changed amber, deleted red) and the diff beside it. `compare` is what a pull
  request shows, from where the two parted, not a plain diff of two tips. Unchanged lines fold into
  `⋯` rows that open 20 at a time or all; `f` shows the whole file. Comments on a diff line reach
  the model with the line in the new file, or the old one for a line taken out.
- Every other action of the `git` tool is in `/git` too, typed as git takes it, and runs through
  the tool's own code: the user and the model get the same results, and no git command is needed.
  Actions that change the repository wait while the model works, since the model may be editing
  the same files; reading ones run at once.
- A repository after the action makes `/git` work from a folder above the repositories. A word is
  the repository when it is one, or a folder outside this folder's repository; `compare` with two
  words always takes the first, so the branch is never mistaken for a folder. The repository goes
  before the branch so tab can offer that repository's branches.
- `/git branch` switches through the same code as the tool's `switch`, so it refuses over
  uncommitted changes and undoes itself when it cannot write the files.
- `!command` runs in the shell without a terminal, so a pager or an editor will not work. It runs
  beside the model, never in its turn; esc stops the model first, then the command. The model gets
  the command and its output (8 KB, start and end) with the next message, not at once, so a
  command run to look at something does not cost a turn.
