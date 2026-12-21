package boundary

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	api "go.opentelemetry.io/otel/trace"
)

func recorder(t *testing.T) (api.Tracer, *tracetest.SpanRecorder) {
	t.Helper()
	r := tracetest.NewSpanRecorder()
	tp := trace.NewTracerProvider(trace.WithSpanProcessor(r), trace.WithSampler(trace.AlwaysSample()))
	t.Cleanup(func() {
		if err := tp.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return tp.Tracer("boundary"), r
}

func TestWire(t *testing.T) {
	for _, tt := range []struct {
		name                             string
		inject, extract, corrupt, linked bool
	}{
		{"missing_inject", false, true, false, false},
		{"missing_extract", true, false, false, false},
		{"bad_header", true, true, true, false},
		{"round_trip", true, true, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr, rec := recorder(t)
			p := propagation.TraceContext{}
			ctx, caller := tr.Start(context.Background(), "reserve", api.WithSpanKind(api.SpanKindClient))
			outgoing := httptest.NewRequest(http.MethodGet, "http://inventory.test/ready", nil).WithContext(ctx)
			if tt.inject {
				p.Inject(ctx, propagation.HeaderCarrier(outgoing.Header))
			}
			if tt.corrupt {
				outgoing.Header.Set("traceparent", "bad")
			}
			// Only headers cross this boundary. Sharing the client context here would mask both failures.
			incoming := httptest.NewRequest(http.MethodGet, "/ready", nil)
			incoming.Header = outgoing.Header.Clone()
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c := r.Context()
				if tt.extract {
					c = p.Extract(c, propagation.HeaderCarrier(r.Header))
				}
				_, child := tr.Start(c, "inventory", api.WithSpanKind(api.SpanKindServer))
				defer child.End()
				w.WriteHeader(http.StatusNoContent)
			})
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, incoming)
			caller.End()
			spans := rec.Ended()
			if w.Code != 204 || len(spans) != 2 {
				t.Fatalf("http=%d spans=%d", w.Code, len(spans))
			}
			server, client := spans[0], spans[1]
			same := server.SpanContext().TraceID() == client.SpanContext().TraceID()
			parent := server.Parent().SpanID() == client.SpanContext().SpanID()
			remote := server.Parent().IsRemote()
			t.Logf("http=%d same_trace=%t caller_is_parent=%t remote=%t", w.Code, same, parent, remote)
			if same != tt.linked || parent != tt.linked || remote != tt.linked {
				t.Fatal("unexpected parentage")
			}
		})
	}
}

// The response codes come from a short, deterministic script. No request is sent.
func checkout(ctx context.Context, tr api.Tracer, script []int) {
	ctx, root := tr.Start(ctx, "checkout")
	defer root.End()
	for i, status := range script {
		_, attempt := tr.Start(ctx, "inventory.attempt", api.WithSpanKind(api.SpanKindClient))
		attempt.SetAttributes(attribute.Int("http.response.status_code", status), attribute.Int("app.attempt", i+1))
		if status >= 500 {
			attempt.SetStatus(codes.Error, fmt.Sprintf("upstream HTTP %d", status))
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
}

func TestRetries(t *testing.T) {
	for _, tt := range []struct {
		name               string
		script             []int
		total, bad, failed int
	}{
		{"no_retry", []int{200}, 1, 0, 0},
		{"recovered", []int{503, 200}, 2, 1, 0},
		{"exhausted", []int{503, 503}, 2, 2, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tr, rec := recorder(t)
			checkout(context.Background(), tr, tt.script)
			spans := rec.Ended()
			if len(spans) != tt.total+1 {
				t.Fatalf("got %d spans", len(spans))
			}
			root := spans[tt.total]
			if root.Name() != "checkout" || root.Parent().IsValid() {
				t.Fatal("missing checkout root")
			}
			bad, failed := 0, 0
			if root.Status().Code == codes.Error {
				failed++
			}
			for i, s := range spans[:tt.total] {
				if s.Name() != "inventory.attempt" || s.Parent().SpanID() != root.SpanContext().SpanID() || s.SpanContext().TraceID() != root.SpanContext().TraceID() {
					t.Fatal("unexpected retry topology")
				}
				attrs := attribute.NewSet(s.Attributes()...)
				code, ok := attrs.Value("http.response.status_code")
				if !ok || code.AsInt64() != int64(tt.script[i]) {
					t.Fatal("missing response code")
				}
				if s.Status().Code == codes.Error {
					bad++
				}
			}
			t.Logf("failed_attempts=%d/%d failed_checkouts=%d/1", bad, tt.total, failed)
			if bad != tt.bad || failed != tt.failed {
				t.Fatal("failed operation counted at wrong level")
			}
		})
	}
}
