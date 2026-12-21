# Three failed attempts, one failed checkout. Pick the right denominator

An inventory outage starts just as a retry policy rolls out. The checkout team sees one failure in three requests. The inventory dashboard shows three failures in five calls. Both counts can be correct. Here is a reproducible way to check which one should drive a customer-impact alert.

## Replay three delivery paths

Run [TestRetries](boundary_test.go) in this repository with Go 1.23.4. The command selects just the retry experiment and prints the counts from the in-memory OpenTelemetry recorder. It uses predetermined HTTP statuses and performs no network requests to an inventory service.

```sh
go test -count=1 -v -run '^TestRetries$' .
```

| Script | Failed calls | Failed checkouts |
| --- | --- | --- |
| 200 | 0 of 1 | 0 of 1 |
| 503 then 200 | 1 of 2 | 0 of 1 |
| 503 then 503 | 2 of 2 | 1 of 1 |
| Combined | 3 of 5 | 1 of 3 |

The middle row exposes the problem most clearly. The customer got a successful answer. The first call failed, and the service had to pay for a second attempt.

## Put each event on the right span

Keep the context returned by the outer operation. Start each attempt from that same context. This gives each one a common parent. End the attempt inside the loop so the first span cannot absorb the duration of the second call.

```go
ctx, root := tr.Start(ctx, "checkout")
defer root.End()
for i, status := range script {
    _, attempt := tr.Start(ctx, "inventory.attempt",
        api.WithSpanKind(api.SpanKindClient))
    attempt.SetAttributes(
        attribute.Int("http.response.status_code", status),
        attribute.Int("app.attempt", i+1),
    )
    if status >= 500 {
        attempt.SetStatus(codes.Error, "upstream failure")
    }
    attempt.End()
    if status == 200 {
        return
    }
    if status < 500 {
        break
    }
}
root.SetStatus(codes.Error, "inventory unavailable")
```

In this fixture only 200 counts as success. Replace that predicate with the API contract for a real service. The example has no sleep, jitter or network client. It models the placement of telemetry around attempts.

## Turn the test into an alert check

Build two ratios over the same interval. For checkout impact, select only completed checkout operations and divide the failed count by the total. For inventory health, select only outbound inventory attempts and use the same calculation. Track attempts per checkout separately. The recorded example has five attempts for three checkouts, or about 1.67 calls per checkout.

Keep both populations distinct even when their spans arrive in the same backend. Counting all eight spans together would mix failed parents with their failed children. Averaging the three per-row failure percentages would also give unequal workloads equal weight.

Finally, test a permanent failure and a recovered retry after any change to instrumentation. The former must mark the checkout as failed once. The latter should preserve the failed child while leaving the checkout successful. In a sampled production environment use unsampled operation counters for the alert ratio and traces to investigate individual examples.

[Go trace SDK](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace) · [In-memory span recorder](https://pkg.go.dev/go.opentelemetry.io/otel/sdk/trace/tracetest)
