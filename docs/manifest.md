# Manifest

A manifest is a KDL file. Pass it to [`rtr serve -m`](cli.md):

```kdl
at :8050 {
    proxy to=:8080
}

at *:8051 {
    proxy to=app:8080
}
```

Each `at` opens a separate HTTP listener. It takes one bind address and contains exactly one `proxy` with a `to` property. Every request on that listener goes to the same upstream, regardless of the request hostname. The original host, path, and query are forwarded.

## Addresses

| Address | Meaning |
| --- | --- |
| `:8050` | Shorthand for `localhost:8050`, on either side. |
| `*:8051` | All IPv4 interfaces. Allowed only in `at`. |
| `app:8080` | An explicit hostname and port, such as a service on the same Compose network. |
| `"127.0.0.1:8080"` | A quoted IPv4 address. |
| `"[::1]:8080"` | A quoted, bracketed IPv6 address. |

Use a decimal port from `1` to `65535`. Quote IP literals; hostnames and the shorthands above can be left unquoted. Upstream addresses are plain `host:port` values, not URLs: `rtr` uses HTTP and does not accept a scheme or path in `to`.

Inside a container, `localhost` means the container itself. To reach a different container, use its service name. To publish a proxy port through Docker, bind it to `*` inside the container.

## Validation and startup

- Invalid KDL, unknown nodes or properties, and repeated `to` properties are errors.
- Duplicate binds are rejected after normalization. For example, `:8050` and `localhost:8050` conflict.
- If any bind cannot open, no proxy starts serving. An upstream does not have to be running at startup; requests fail with `502` if it is unreachable or `504` if it times out.
- Empty or comment-only manifests are valid. They warn and exit without opening listeners.
