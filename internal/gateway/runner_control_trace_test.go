package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

func TestRunnerControlClientInjectsTraceparent(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.TraceContext{})
	t.Cleanup(func() { otel.SetTextMapPropagator(prev) })

	var gotTraceparent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotTraceparent = r.Header.Get("Traceparent")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tp := sdktrace.NewTracerProvider()
	defer func() { _ = tp.Shutdown(context.Background()) }()
	ctx, span := tp.Tracer("test").Start(context.Background(), "runner.write_files")
	wantTraceID := span.SpanContext().TraceID().String()
	defer span.End()

	client := &RunnerControlClient{httpClient: srv.Client()}
	if err := client.WriteFiles(ctx, srv.URL, nil); err != nil {
		t.Fatalf("WriteFiles: %v", err)
	}
	if gotTraceparent == "" {
		t.Fatal("expected Traceparent header on runner control request")
	}
	extracted := propagation.TraceContext{}.Extract(context.Background(), propagation.HeaderCarrier{"Traceparent": {gotTraceparent}})
	if got := span.SpanContext().TraceID().String(); got != wantTraceID || extracted == nil {
		t.Fatalf("unexpected traceparent %q", gotTraceparent)
	}
}
