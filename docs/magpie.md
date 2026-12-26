# Magpie and Linker

[Magpie](https://github.com/yetone/magpie) is a gateway for AI accounts on
your computer. It connects to every AI provider itself, so its connections
do not follow the route you choose for the programs that use it. Give it a
proxy port of its own and choose the line there.

## Give it a port

```bash
linker listener add --name magpie --listen 127.0.0.1:7930 --policy "AI"
linker listener remove --name magpie
```

1. Choose what it goes through with `--policy`: a policy group or a line, for
   example the one your AI rules use.
2. Paste the address, e.g. `http://127.0.0.1:7930`, into the proxy setting of a
   provider or key in Magpie.

Listeners can also be added under **Settings › Advanced › Listeners**. Before
you remove the port, clear the address in Magpie, or its requests fail. The
port works while Linker is on, and its line applies in rule mode. If you send
your AI rules to another group or line later, change the listener too.

Which lines work with ChatGPT, Claude and Gemini: see
[service checks](service-checks.md).

`linker app list` shows `magpie` with a free address while Magpie runs.

## What Linker looks at

Whether something listens on `127.0.0.1:3425`, Magpie's usual port, and which
program that is; on macOS and Linux also whether a program named `magpie`
used the network through Linker. (Windows has another well-known program of
that name, so there only the port counts.) Linker sends Magpie no request,
does not read or write its settings, and touches no keys.
