# Iroh HTTP routes

Forward `http://localhost:8080` on a laptop to `http://localhost:8090` on another machine. Both run `rtr`. Only the endpoints use Iroh; the browser and backend speak ordinary HTTP. This is not a VPN or an arbitrary TCP forwarder.

## Build and create identities

Build with `-tags iroh` to enable Iroh routes and `keygen`. Without the tag, `rtr` supports HTTP only. `CGO_ENABLED` selects the backend at build time:

```sh
# Pure Go: no C compiler or native libraries needed.
CGO_ENABLED=0 go build -tags iroh -o rtr ./cmd/server

# Rust FFI: Linux amd64/arm64 only, requires a C compiler.
CGO_ENABLED=1 go build -tags iroh -o rtr ./cmd/server
```

The pure Go build uses [tmc/go-iroh](https://github.com/tmc/go-iroh). The FFI build uses [iroh-go](https://docs.iroh.computer/languages/go) with prebuilt native libraries. Neither requires a daemon or Rust toolchain. On other platforms, explicitly set `CGO_ENABLED=0` for Iroh. With cgo enabled there is no fallback: unsupported targets build HTTP only.

Both backends use the same manifests, keys, endpoint IDs, and `rtr/http/1` protocol. **Reuse your existing key** when switching builds. For a new identity:

```sh
./rtr keygen personal.key
```

Run `keygen` separately on **each machine**. It creates a new 32-byte private key (mode `0600` on Unix, no overwrite) and prints the 64-character hexadecimal public endpoint ID. Exchange only the printed IDs over a trusted channel. Keep the files private and out of version control. Paths are relative to the process working directory, not the manifest; use absolute paths for services. No `~` expansion.

## Across the internet

The following example explicitly opts **both** identities into public discovery and relays. Replace each placeholder with the other machine's public ID.

Laptop (`rtr.kdl`):

```kdl
iroh personal public=#true {
    key-file "personal.key"
    peer home "<server-id>"
}

at :8080 {
    proxy to="iroh://home/backend" via=personal
}
```

Home server (`rtr.kdl`):

```kdl
iroh server public=#true {
    key-file "personal.key"
    peer laptop "<laptop-id>"
}

at "iroh://backend" via=server {
    allow laptop
    proxy to=:8090
}
```

Start the backend on the home server, then run `./rtr serve -m rtr.kdl` on both machines. On the laptop, run `curl http://localhost:8080/`. The provider forwards the original HTTP Host, path and query. The local listener is accessible to other local processes; binding `*:8080` would also let other machines use your identity through that listener.

`public=#true` enables Iroh's n0 [address lookup](https://docs.iroh.computer/connecting/dns-address-lookup) and relay defaults. The pure-Go build publishes its connected relay, not its local IP addresses, and looks up peers through DNS and PKARR. Iroh can use a direct path or carry encrypted traffic through a relay. Infrastructure can observe metadata such as endpoint IDs, IP addresses, timing and traffic volume. Connection success depends on network policy and service availability. Public lookup does **not** authorize access to any service.

## Direct addresses without public infrastructure (default)

Omit `public` or set `public=#false` for no public Iroh discovery or relays. Replace only the `iroh` blocks above with the following. The server must have a reachable UDP address; adjust the example IP and firewall rules for your network.

Laptop:

```kdl
iroh personal {
    key-file "personal.key"
    peer home "<server-id>" {
        address "192.168.1.50:7777"
    }
}
```

Home server:

```kdl
iroh server port=7777 {
    key-file "personal.key"
    peer laptop "<laptop-id>"
}
```

- `port` fixes the endpoint's UDP port on wildcard interfaces (1–65535). Omit it for automatically selected ports. This is separate from the local HTTP port.
- An outgoing private route requires at least one `address` on the selected peer. Repeat it for multiple IP literals, including bracketed IPv6 (`"[2001:db8::1]:7777"`). An inbound-only peer needs just its ID.
- Private mode disables public infrastructure, **not** internet connectivity. Explicit publicly routable addresses still work. Two machines behind unrelated NATs may need `public=#true` or a separately configured reachable path.

## Multiple identities and access control

Define one `iroh NAME` per private key. Names are local, case-sensitive, and independent across machines. Identity, peer and service names use 1–255 ASCII letters, digits, `_` or `-`. Peers are scoped to one identity. `via` selects the local identity, not the remote peer. It can be omitted only when there is exactly one identity.

For example, with `personal` and `work` identities each defining a peer called `home`, a single HTTP listener can select different identities by host:

```kdl
at :8080 {
    proxy to="iroh://home/backend" via=personal {
        host personal.localhost
    }
    proxy to="iroh://home/backend" via=work {
        host work.localhost
    }
    proxy to=:3000 {
        host dev.localhost
    }
}
```

- `at "iroh://SERVICE" via=NAME` exports only that service on that identity. Repeat `allow PEER` for each permitted peer. At least one is required. The check uses the authenticated remote ID, not the HTTP Host or headers. Declaring a `peer` alone does not grant access.
- `proxy to="iroh://PEER/SERVICE" via=NAME` uses a separate HTTP connection pool per route. The provider chooses the actual backend. Unknown services and denied peers fail as upstream errors (`502`). A timeout may return `504`.
- Bindings containing any Iroh route are manifest-only, including mixed listeners. Restart to change them. Ordinary HTTP bindings remain manageable through the [admin API](admin.md). Never forward the unauthenticated admin API.

## Test both backends

On Linux amd64/arm64 with a C compiler, run the shared tests plus both directions of the mixed-backend test:

```sh
dir=$(mktemp -d)
CGO_ENABLED=0 go build -tags iroh -o "$dir/pure" ./cmd/server
CGO_ENABLED=1 go build -tags iroh -o "$dir/ffi" ./cmd/server
CGO_ENABLED=0 RTR_IROH_PROVIDER="$dir/ffi" go test -count=1 -tags iroh ./...
CGO_ENABLED=1 RTR_IROH_PROVIDER="$dir/pure" go test -count=1 -tags iroh ./...
```

`TestIrohInterop` starts the specified provider binary and checks HTTP forwarding and peer authorization over loopback UDP. It skips when `RTR_IROH_PROVIDER` is unset. These tests do not contact public discovery or relay services.
