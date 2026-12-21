# Trace boundary labs

Two short, executable investigations of misleading telemetry. Each one starts with a symptom, includes a failing control and checks the repair against spans recorded in memory.

1. [HTTP 204, two traces. Find the missing handoff](handoff.md)
2. [Three failed attempts, one failed checkout. Pick the right denominator](retries.md)

With Go 1.23.4, run `go test -count=1 -v ./...` to execute all seven cases. The first run downloads the pinned Go dependencies. The examples use synthetic inputs, no live endpoint and no exporter. The retry scenario is a teaching fixture, not a production retry policy.

Code and writing samples developed with AI assistance. All results quoted here are from local Go tests.
