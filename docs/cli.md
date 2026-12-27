# CLI

Run `rtr` from the checkout with `go run ./cmd/server`. If you already built the binary, use `rtr` instead.

## `serve`

Start the HTTP reverse proxy with a [manifest](manifest.md):

```sh
go run ./cmd/server serve -m rtr.kdl
# Equivalent long form:
go run ./cmd/server serve --manifest rtr.kdl
```

`-m` / `--manifest` takes a file path. The file is read once at startup; restart `rtr` to apply changes. Manifest mode ignores `PORT`. An empty or comment-only manifest prints a warning and exits successfully.

Without a manifest, `serve` starts a plain HTTP server with no proxy routes. It listens on all interfaces on port `8080` by default. Use `PORT` to select a different port:

```sh
PORT=8050 go run ./cmd/server serve
```

Use `serve --help` to list options. Ctrl+C or SIGTERM starts graceful shutdown, giving active requests up to 30 seconds to finish.

## `keygen FILE` (Iroh build only)

Run `rtr keygen personal.key` to create a private key and print its public endpoint ID. Existing files are never overwritten. See [Iroh build instructions and examples](iroh.md).
