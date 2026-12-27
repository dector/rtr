# Admin API

Enable live management with this top-level [manifest](manifest.md) node:

```kdl
admin on=#true port=1234
```

The API listens on `127.0.0.1:1234`, separately from the proxy listeners. **It has no authentication. Do not expose it through a proxy, tunnel, or port forward.**

A *binding* is one listening address and all its proxy routes—the equivalent of one `at` block. The manifest is the starting snapshot. You can remove an ordinary HTTP binding regardless of whether it came from the manifest or the API. [Iroh](iroh.md) listeners and bindings with any Iroh upstream are manifest-only: the API cannot list, add or remove them. Changes affect only the running process; restarting reloads the manifest and assigns new UIDs. UIDs are eight characters from `23456789abcdefghjkmnpqrstuvwxyz`.

## List bindings

`GET /api/v1/manage` returns `200 OK` with bindings sorted by normalized bind address:

```json
{
  "bindings": [
    {
      "uid": "7km3wp9z",
      "bind": "localhost:8050",
      "proxies": [
        { "to": "app:8080", "hosts": ["app.example.com"] }
      ]
    }
  ]
}
```

If no bindings are live, the response is `{"bindings":[]}`. Catch-all routes omit `hosts`.

## Change bindings

Send one JSON object to `POST /api/v1/manage` with `Content-Type: application/json`. Request bodies are limited to 1 MiB. The following examples show the request bodies.

### Add a binding

```json
{
  "op": "add",
  "bind": ":8051",
  "proxies": [{ "to": "api:8080" }]
}
```

Returns `201 Created` with a body such as `{"uid":"4qw8n2cx"}`. `bind`, `to`, and `hosts` follow the same [address](manifest.md#addresses) and [routing](manifest.md#hostname-routing) rules as the manifest. Omit `hosts` for a catch-all route; it must be the binding’s only route.

### Remove a binding

```json
{ "op": "remove", "uid": "4qw8n2cx" }
```

Returns `204 No Content`. Removing a binding closes its listener and can interrupt active requests. Use the list endpoint to look up UIDs for bindings loaded from the manifest.

### Apply a batch

```json
{
  "op": "batch",
  "operations": [
    { "op": "remove", "uid": "7km3wp9z" },
    {
      "op": "add",
      "bind": ":8052",
      "proxies": [{ "to": "web:8080" }]
    }
  ]
}
```

Returns `200 OK` with results in request order:

```json
{
  "results": [
    { "op": "remove", "uid": "7km3wp9z" },
    { "op": "add", "uid": "6t4hwy3p" }
  ]
}
```

A batch must contain at least one operation and cannot contain another batch. Changes are all-or-nothing. If any operation fails, none are applied. A batch cannot remove and re-add the same bind address: new addresses must be available before any removal takes effect.

## Common errors

| Status | Meaning |
| --- | --- |
| `400 Bad Request` | Invalid JSON, operation, or binding configuration. |
| `404 Not Found` | No live binding has the requested UID. |
| `409 Conflict` | A bind address is already in use or appears more than once in a batch. |
| `413 Content Too Large` | The request body exceeds 1 MiB. |
| `415 Unsupported Media Type` | The POST is missing `Content-Type: application/json`. |

Operation errors include an `error` message. If a batch fails at a specific operation, the response also includes its zero-based `index`.
