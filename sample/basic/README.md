# Basic reverse proxy

From the repository root, paste this into your shell. You need Go, curl, and free local ports 8050, 8051, 18080, and 18081.

```sh
# Start two upstreams and rtr, curl both proxy ports, then stop everything.
./sample/basic/run.sh
```

Expected replies:

```text
first: GET /hello?name=rtr
second: GET /hello?name=rtr
```

The [manifest](rtr.kdl) sends port 8050 to the `first` server on port 18080 and port 8051 to the `second` server on port 18081. Both upstreams use the same [Go server](server.go) with different `-port` and `-name` flags.
