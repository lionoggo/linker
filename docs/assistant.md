# AI assistant

Linker has an AI assistant built in. Ask it about your network in your own words ("why is ChatGPT slow?", "send Cursor through Japan", "make a group that always uses the fastest US line"). It looks at Linker's state, explains what it finds, and suggests changes. **It never changes anything by itself:** every change it suggests shows up as a card with exactly what would change, and nothing happens until you apply it.

It uses a model service you choose, with your own API key. Design: [design-ai-and-plugins.md](design-ai-and-plugins.md).

## Set it up

You need one of:

| Provider | What you give | Notes |
| --- | --- | --- |
| Anthropic (Claude) | An API key from the Claude Console | Default model `claude-sonnet-5-5`; `claude-opus-5-5` and `claude-haiku-5-5` are in the model menu with their prices |
| OpenAI-compatible | The service's address, a model name, and a key if it needs one | OpenAI, DeepSeek, Qwen, Moonshot, OpenRouter, or a model on your own computer (Ollama `http://127.0.0.1:11434/v1`, LM Studio) |

In the app: **AI assistant** → **Set up**. With the CLI:

```bash
linker assistant set-key --provider anthropic --key - < key.txt       # the key on stdin, never on the command line
linker assistant set-key --provider anthropic --key-file key.txt --dry-run   # check a key with one small call; saves nothing
linker assistant set --model claude-opus-5-5 --effort high
linker assistant set --provider openai --base-url http://127.0.0.1:11434/v1 --model qwen3:14b
linker assistant set --model "qwen3-32b, qwen-plus"   # several: the next is used when the service has no model by the earlier name
linker assistant show
```

The model is its id exactly as the service lists it (Alibaba Bailian, for instance: `qwen-plus`, `qwen-flash`, `qwen3-32b`; DeepSeek: `deepseek-chat`). You may give several, separated by commas (spaces around them don't matter): a chat uses the first, and moves to the next only when the service answers that it has no model by that name. **Check key** sends one small call to each and names the ones the service does not know, with its HTTP status and its own error code and message (never the key). Linker itself refuses an id only when it is longer than 200 characters or has a character ids don't have (quotes, control characters); at most 8 ids.

The key is kept in the system keychain (macOS), with Windows data protection, or in an encrypted file elsewhere. Changing the address of an OpenAI-compatible service forgets its key, so a new address never receives the key given for the old one. Linker never shows it again, never logs it and never puts it in backups or diagnostics. `linker assistant remove-key --provider anthropic` forgets it.

Thinking models on an OpenAI-compatible service work with tools: the reasoning a service streams (`reasoning_content`, as DeepSeek and Kimi send it) is kept with each answer and sent back unchanged to that service on the next calls, as DeepSeek requires. It is never shown, logged or counted as the answer, and goes only to the address it came from. It makes a saved chat larger, within the usual limits. A chat started with an earlier Linker has answers saved without it, so DeepSeek's thinking mode refuses its next message (HTTP 400): start a new chat. OpenRouter's `reasoning_details` are not sent back yet.

Calls to the model service go through Linker's own proxy while Linker is on, so your rules decide the route; a service on your own computer or network is called directly.

## Hand chats to Claude Code

If Claude Code is installed on this computer, the assistant can hand chats to it instead: it uses Claude Code's own sign-in and plan, so Linker needs no key.

In the app: **AI assistant → Set up** (or the settings button in the chat) shows a **Claude Code** choice once Linker finds it, with the model (Claude Code's default, Sonnet, Opus or Haiku). Or from a terminal:

```bash
linker assistant set --provider claude-code
```

Linker runs `claude -p` with **no built-in tools** (no shell, no files: they are switched off, denied by name, and the `dontAsk` permission mode refuses anything not allowed) and only Linker's tools, served by `linker mcp --propose`. Those follow the assistant's rules exactly: reading runs, every change becomes a card you apply, nothing secret is shown, links you pasted stay on this computer. The tools work only while Linker is waiting for an answer in that chat. Later messages in the chat continue the same Claude Code session. `linker assistant show` lists the Claude Code it found.

Claude Code still loads your own setup: hooks, `CLAUDE.md` files and plugins in your Claude Code settings run as they would in a terminal (Linker turns off only its built-in tools and other MCP servers). If a hook of yours runs commands, it runs them for these chats too. One answer may take at most 15 minutes; after that Linker stops Claude Code. On Windows Linker runs `claude.exe` (the native installer's, or the one an npm install links), never the `claude.cmd` script. Linker's instructions are passed in a file (`--append-system-prompt-file`), and its folder and settings under `assistant/run` are removed with the chat.

Codex is not offered yet: its shell can't be switched off from the command line, and with a shell it could change Linker through the `linker` command without asking you.

## Ask

In the app, type in the chat. With the CLI:

```bash
linker assistant ask --text "why does github.com go through Proxy?"
linker assistant ask --conversation c-0a1b2c3d4e5f --text "and api.github.com?"
linker assistant list
linker assistant get --id c-0a1b2c3d4e5f
```

The assistant answers in the app's language (`--lang zh` on the CLI).

## Suggestions you apply

When the assistant wants to change something, Linker first checks the change with a dry run and shows a card: what would be added, removed or changed, and any warnings (for example that a change closes connections). The card's button names the change. Apply it, or leave it:

```bash
linker assistant apply --proposal p-0a1b2c3d4e5f --dry-run   # check it again
linker assistant apply --proposal p-0a1b2c3d4e5f
linker assistant reject --proposal p-0a1b2c3d4e5f
```

- If Linker's settings changed after the card was made, applying shows a fresh preview instead (`assistant.preview_stale`); apply again after looking at it.
- A suggestion is valid for 30 minutes, and is applied once: while it is being applied, a second Apply (another click, the CLI) is refused.
- Changes to the profile save a recovery point first; the applied card has **Undo** (CLI: `linker profile restore --backup <backup_id>`). Choosing a line, modules and other changes outside the profile have no recovery point.
- Suggestions that cut traffic or remove things (turning Linker off, closing connections, removing a group) have a red button. When the assistant made one after reading data that others wrote (line names from a subscription, your request history, logs), the card says so: check it is what you asked for.
- The assistant itself cannot apply its suggestions: Linker refuses that (`assistant.self_apply`).

What it may do without asking: read Linker's state (status, routes, requests, latency, rules, logs, ...), and refresh things that change no setting (update subscriptions and rule lists, save a recovery point).

## What is sent to the model service

Sent: what you type, and Linker's state as the assistant reads it: names of lines, groups and subscriptions, rules, the sites and apps in your request history, latencies, and log lines.

Never sent: passwords, UUIDs and keys of your lines, server addresses (the model sees `server#1`, `server#2`, ...), subscription, module and rule-list addresses (masked), the API token, your model API key. The masking is the same as for a diagnostics report.

Links and keys you paste into the chat stay on your computer: the model sees `⟨secret:1⟩`. Recognised are share links (`ss://`, `vless://`, …), web addresses with a query, user part or token-like path, UUIDs, long random-looking strings (24 characters or more), and any value after a word like `password`, `uuid`, `token`, `secret`, `key` or `psk` (`password: abc123`, `"uuid": "…"`), unless it is a setting word (`auth: true`, `token: none`) or a number shorter than 6 digits. A short password typed on its own in a sentence ("it's abc123") is **not** recognised: write it as `password: abc123`, or don't paste it. The app shows "1 link or key kept on this computer" under your message.

The real value is used only in a suggestion you apply, and only where the handle is a whole setting (a subscription address, say): no tool the assistant runs by itself ever receives it, and a handle inside a longer value (an address with the handle in its query) is refused. A suggestion that uses one has no preview, since the preview would already need the secret; the card shows its settings with the handle. Anything a tool echoes back is masked again before the model sees it.

## Conversations

Kept on this computer in Linker's data folder (`assistant/`, readable only by you): the last 50, for up to 30 days. Links you pasted are kept encrypted beside them. They are not in backups, WebDAV uploads or diagnostics. Delete them with `linker assistant remove --id all`, or in the app's chat history.

## Cost and limits

You pay the model service for what the assistant uses. The app shows an estimate for each chat and for the month (from list prices; your bill is what counts). To cap it: `linker assistant set --budget 5` refuses new questions once the month's estimate reaches $5, and stops an answer at its next model call when the estimate gets there mid-answer.

One answer uses at most 20 model calls and 40 tool calls; a tool result sent to the model is cut at 24 KB. Two answers can run at once. A very long chat (3000 steps) asks you to start a new one.

## On iPhone and Android

Settings → **AI assistant** opens the same chat: set up a provider and key, ask, apply or decline the cards. The key is kept in the iPhone's Keychain (this device only, readable after the first unlock), or on Android encrypted with an AES key that never leaves the phone's Android Keystore; a key an earlier version kept in Linker's encrypted file moves there the first time it is used. The same goes for the WebDAV password and the backup passphrase. Calls to the model service go through the VPN when Linker is on, like any other app's. Handing chats to Claude Code is desktop only.

## On a router (LAN web page)

On a router or server where Linker's web page is served to the LAN, the assistant is off for that page until you allow it on the router:

```bash
linker assistant set --lan-web
```

The key is then kept on the router.

## Troubleshooting

| Reason code | Meaning |
| --- | --- |
| `assistant.not_setup` | No key or model yet |
| `assistant.key_invalid` | The service refused the key (`status`) |
| `assistant.provider` | The service answered with an error (`status`); 429 and 5xx are worth retrying |
| `assistant.model_missing` | The service says it has no model by that name (`model`, `status`, `detail`: its own error code and message): copy the id from its model list |
| `assistant.model_bad` | Linker refused a model id (`model`): too long, or a character ids don't have |
| `assistant.network` | The service could not be reached: check the route for it in Linker, or your connection |
| `assistant.budget` | This month's budget is used up |
| `assistant.limit` | An answer reached its limits; ask more narrowly |
| `assistant.refused` | The model declined |
| `assistant.model_changed` | The chat used another model: start a new one |
| `assistant.lan_off` | Not allowed on the LAN web page |
| `assistant.delegate` | Claude Code could not run or answer (run `claude` in a terminal to check it is signed in), or a tool call came outside an answer |
