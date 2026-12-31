# Scroll

A Go library for Druid Scroll definitions, release planning and OCI artifacts.
Requires Go 1.25 or newer. Install with `go get github.com/highcard-dev/scroll@v0.0.2`.

## One interface

Use `scroll.New()` to obtain a stateless [Service](service.go). Registry connections, credentials, command execution and deployment policy belong to the caller.

| Operation | Contract |
|---|---|
| Load / Parse | Read scroll.yaml from a directory or strict YAML bytes. Shell variables stay literal. |
| Marshal | Write canonical YAML and preserve the distinction between omitted and empty volume chunks. |
| Validate / ValidatePort | Check semantics without filesystem access. HTTP routes require authentication by default. Internal ports have no external endpoint. Only publicRoutes allow anonymous HTTP requests. |
| Plan | Resolve a release, category or snapshot from a filesystem. Inspect Diagnostics, Layers, TotalBytes and FileCount before upload. |
| Pack | Build an OCI 1.1 manifest in caller-provided content storage from the frozen selection. Changed file contents invalidate the plan. |
| ReadFile / Extract | Read an individual layer by name or verify blobs and extract into a destination directory. Use a fresh staging directory before replacing installed state. |
| Schema | Generate the [JSON Schema](scroll.schema.json) for editors and structural checks. Go validation remains authoritative. |

## Building a release

```go
func build(ctx context.Context, dir string, store content.Storage) (v1.Descriptor, error) {
    svc := scroll.New()
    root, err := os.OpenRoot(dir)
    if err != nil { return v1.Descriptor{}, err }
    defer root.Close()
    def, err := svc.Load(dir)
    if err != nil { return v1.Descriptor{}, err }
    plan, err := svc.Plan(ctx, def, root.FS(), scroll.PlanOptions{Strict: true})
    if err != nil { return v1.Descriptor{}, err }
    for _, d := range plan.Diagnostics {
        log.Printf("%s %s %s %s", d.Severity, d.Path, d.Message, d.Hint)
    }
    if err := plan.Diagnostics.Err(); err != nil { return v1.Descriptor{}, err }
    return svc.Pack(ctx, plan, store, scroll.PackOptions{})
}
```

Here `content` is `oras.land/oras-go/v2/content` and `v1` is `github.com/opencontainers/image-spec/specs-go/v1`. Keep the source open until Pack completes. Use a local OCI store and publish the returned descriptor through your registry client.

## File selection

**Omitting chunks includes all local files in that volume, including hidden files.** Review the plan before publishing. Warnings are nonblocking and sensitive filename detection is heuristic.

| Volume declaration | Selection relative to data/game |
|---|---|
| `game: {size: 1Gi}` | One layer for the populated volume |
| `game: {size: 1Gi, chunks: []}` | No packaged files |
| `game: {size: 1Gi, chunks: [{path: .}]}` | Explicit whole volume |
| `game: {size: 1Gi, chunks: [{path: public}, {path: server.cjs}]}` | Two selected layers |

Empty volumes are valid. Missing explicit chunks warn because install commands may generate them. Use forward slashes for logical paths, including on Windows. Snapshots include all data independently of release selection. Set PreserveReleaseManifest for standalone backup artifacts that embed manifest.json.

## Verification

Run `go test -race ./...`, `go vet ./...` and `go run ./cmd/schema > scroll.schema.json`. CI exchanges an OCI layout between Windows and Linux.

The definition and validation code originated in the MIT-licensed [Druid CLI](https://github.com/highcard-dev/druid-cli).

Every mount and UI declaration must name a declared volume. Place files under data/<volume> and declare chunks only within the volume. Definitions without persistent storage can omit volumes. Top-level chunks and unnamed mounts are rejected.

## Routing changes for v0.0.3

The port fields `access` and `visibility` are rejected. Use a fixed internal port for services without an external endpoint. External HTTP requires a token by default. Omit a method only when every verb, including writes, may be public. Exact matches cover one path. Prefixes match path segments. A protected service can have up to 16 public rules.

```yaml
ports:
  - {name: api, protocol: http, port: 8080}
  - name: site
    protocol: http
    port: 8081
    publicRoutes:
      - path: {type: PathPrefix, value: /}
  - name: socket
    protocol: http
    port: 8082
    publicRoutes:
      - method: GET
        path: {type: Exact, value: /ws}
  - {name: db, protocol: tcp, port: 5432, internal: true}
```

### Streamable HTTP MCP

```yaml
ports:
  - name: tools
    protocol: mcp
    port: 8000
    publicRoutes:
      - method: GET
        path: {type: Exact, value: /health}
  - name: reports
    protocol: mcp
    port: 8001
    mcpPath: /reports/tools
```

Use a unique name and fixed TCP binding per server. The first server uses
`/mcp`. Paths are absolute, literal and canonical (no escapes, query, fragment,
dot segments or trailing slash except root). Both examples require owner
access for MCP. Only an explicit route matching POST at the actual path
permits anonymous use. For example, `{method: POST, path: {type: Exact, value: /mcp}}`
opens the first server, including tools omitted from a directory listing.
An omitted method matches all methods and PathPrefix matches complete path
segments. Internal ports cannot have public routes, assignments or publications.
Use Port.Transport for routing and Port.MCPEndpoint for path and POST access.

## Persistent inference commands

A persistent command may combine `ai:inference`, `storage:read` and `storage:write` permissions with exactly one procedure and no app ID. Storage access also requires an owner grant. Request both storage permissions for read and write access. Inference permission makes the command eligible to call the runtime's model and chat endpoints. Druid resolves the deployment owner’s registered inference gateway automatically. Provider credentials stay on the gateway.

### HTTP request deadlines

An exposed HTTP port (including MCP over HTTP) can set `requestTimeoutSeconds` to an integer from 1 through 600. This limits the entire request and response, including streamed output. Omit it for the platform default. It does not change public access or idle timeouts. Internal ports and TCP, UDP or TLS passthrough cannot set it.
