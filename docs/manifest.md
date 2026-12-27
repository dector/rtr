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

Each ordinary `at` opens a separate HTTP listener at one bind address. Each `proxy` has a `to` property that selects its upstream. A single `proxy` without a `host` filter forwards every request on that listener. The original host, path, and query are forwarded.

## Hostname routing

Use `host` filters to serve multiple upstreams on the same listener:

```kdl
at :8050 {
    proxy to=:8080 {
        host app.example.com
        host www.example.com
    }

    proxy to=:8081 {
        host api.example.com
    }
}
```

A request matches a proxy if any of its `host` filters matches the HTTP `Host` header. In this example, both `app.example.com` and `www.example.com` go to port `8080`, while `api.example.com` goes to port `8081`.

Matches are exact, ignoring case and the request port. Wildcards are not supported. An unmatched host returns `404 Not Found`. An unfiltered `proxy` must be the only proxy on its listener; it cannot serve as a fallback for filtered proxies.

## Addresses

| Address | Meaning |
| --- | --- |
| `:8050` | Shorthand for `localhost:8050`, on either side. |
| `*:8051` | All IPv4 interfaces. Allowed only in `at`. |
| `app:8080` | An explicit hostname and port, such as a service on the same Compose network. |
| `"127.0.0.1:8080"` | A quoted IPv4 address. |
| `"[::1]:8080"` | A quoted, bracketed IPv6 address. |

Use a decimal port from `1` to `65535`. Quote IP literals; hostnames and the shorthands above can be left unquoted. TCP upstream addresses are plain `host:port` values, not URLs: `rtr` uses HTTP and does not accept a scheme or path in `to`.

Inside a container, `localhost` means the container itself. To reach a different container, use its service name. To publish a proxy port through Docker, bind it to `*` inside the container.

## Iroh routes

The optional [Iroh build](iroh.md) also supports `iroh NAME` identities, `at "iroh://SERVICE"` exports and `proxy to="iroh://PEER/SERVICE"` destinations. Select an identity with `via=NAME`. Public discovery and relays are **off by default**. See the [two-machine setup](iroh.md) for keys, direct addresses and `allow` rules.

## Admin API

Add a top-level `admin` node to enable live management:

```kdl
admin on=#true port=1234
```

The API is off by default. You can also disable it explicitly with `admin on=#false`. Only one `admin` node is allowed. `on` is required and must be a KDL boolean. When enabled, `port` is required and must be an integer from `1` to `65535`.

The admin API listens separately on `127.0.0.1`, even when the manifest contains no `at` blocks. It has no authentication; do not expose it through a proxy, tunnel, or port forward.

The manifest is the starting snapshot. The [Admin API](admin.md) can add and remove ordinary HTTP bindings, including those from the manifest, without rewriting the file. Restarting restores the bindings in the manifest.

## Validation and startup

- Invalid KDL, unknown nodes or properties, and repeated `to` properties are errors.
- Duplicate binds are rejected after normalization. For example, `:8050` and `localhost:8050` conflict.
- Duplicate host filters on the same listener are rejected, even if they differ only in case.
- If any proxy or admin bind cannot open, startup fails before serving requests. An upstream does not have to be running at startup; requests fail with `502` if it is unreachable or `504` if it times out.
- If there are no `at` blocks and the admin API is disabled, `rtr` warns and exits without opening listeners. Empty and comment-only manifests are valid.
