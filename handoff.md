# HTTP 204, two traces. Find the missing handoff

The checkout service reports a successful inventory request. The inventory service reports the same status. The trace view still shows two roots. Before changing your collector, check a more local question. Can a request carry its trace through a boundary when the only thing you give the receiver is a copy of the HTTP headers?

## Make the failure visible

In a checkout of this repository, use Go 1.23.4 to run the four cases in [TestWire](boundary_test.go). The first run needs access to the Go module proxy. The test starts neither a listener nor a collector. The flag `-count=1` bypasses cached results. Verbose mode prints the relationships recorded for each request.

```sh
go test -count=1 -v -run '^TestWire$' .
```

All four HTTP responses are 204. Three cases deliberately break propagation. A passing test in those rows means the lab detected the fault.

| Case | Same trace | Caller is parent | Remote parent |
| --- | --- | --- | --- |
| No injection | false | false | false |
| No extraction | false | false | false |
| Invalid header | false | false | false |
| Round trip | true | true | true |

## Avoid an accidental shortcut in the fixture

A handler invoked directly with the outbound request can inherit the caller's Go context. That test can pass with no wire propagation at all. Start the receiving side with a fresh request. Copy the outbound headers and nothing else.

```go
incoming := httptest.NewRequest(http.MethodGet, "/ready", nil)
incoming.Header = outgoing.Header.Clone()
```

The sender writes the W3C trace context after starting its client span. The receiver extracts the headers before starting the server span.

```go
p := propagation.TraceContext{}
p.Inject(ctx, propagation.HeaderCarrier(outgoing.Header))
```

```go
c := p.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
_, child := tr.Start(c, "inventory", api.WithSpanKind(api.SpanKindServer))
defer child.End()
```

The two snippets run on opposite sides of the copy. Moving the injection after the clone recreates the missing-header failure. Moving extraction after span creation leaves the original parent decision in place.

## Decide where to look next

Check the sending interceptor first, then inspect header presence immediately before the receiving middleware extracts context. A missing header at the first point implicates injection. A header that disappears between the two points suggests an intermediary or a header allowlist. If it arrives, compare the active propagator and the order of middleware. Log presence and validation results only. These diagnostics need no request payload or raw tracing header.

Matching trace IDs alone would miss an incorrect parent in the same trace. In this direct two-span fixture the parent span ID must also match and the receiver must recognize the parent as remote. If a gateway legitimately creates another span, compare the receiver with that gateway's outbound span instead.

The in-memory recorder removes export and ingestion from the experiment. Once these assertions pass locally, use a synthetic request to check the deployed path. Missing spans in storage can still come from sampling or export failures.

[Go propagation reference](https://pkg.go.dev/go.opentelemetry.io/otel/propagation) · [W3C Trace Context](https://www.w3.org/TR/trace-context/)
