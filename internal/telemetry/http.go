package telemetry

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type labelsContextKey struct{}

// Labels holds per-request correlation attributes populated after routing
// resolves the target sandbox, then attached to the enclosing server span.
type Labels struct {
	SandboxID        string
	SandboxNamespace string
}

// LabelsForRequest returns the mutable Labels attached to ctx, allocating one
// if none is present yet.
func LabelsForRequest(ctx context.Context) (context.Context, *Labels) {
	if l, ok := ctx.Value(labelsContextKey{}).(*Labels); ok && l != nil {
		return ctx, l
	}
	l := &Labels{}
	return context.WithValue(ctx, labelsContextKey{}, l), l
}

// RoutePatternFunc returns the low-cardinality route template for r
// (for example "/api/v1/tasks/{id}"). Returning "" falls back to "unmatched".
type RoutePatternFunc func(r *http.Request) string

// SkipHealthAndMetrics reports whether r targets a probe or scrape endpoint
// that should be excluded from request tracing and HTTP metrics.
func SkipHealthAndMetrics(r *http.Request) bool {
	switch r.URL.Path {
	case "/healthz", "/readyz", "/livez", "/metrics":
		return true
	default:
		return false
	}
}

// TracingMiddleware opens a server span for each non-probe HTTP request using
// the provided tracer and propagator (never mutating OTel globals). Resolved
// sandbox labels and final HTTP status are recorded after next returns.
func TracingMiddleware(tracer trace.Tracer, prop propagation.TextMapPropagator, routePattern RoutePatternFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if SkipHealthAndMetrics(r) {
				next.ServeHTTP(w, r)
				return
			}
			ctx := prop.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, labels := LabelsForRequest(ctx)
			ctx, span := tracer.Start(ctx, "HTTP "+r.Method,
				trace.WithSpanKind(trace.SpanKindServer),
				trace.WithAttributes(
					attribute.String("http.request.method", r.Method),
				),
			)
			defer span.End()

			rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
			defer func() {
				route := resolveRoutePattern(r, routePattern)
				span.SetName("HTTP " + r.Method + " " + route)
				span.SetAttributes(
					attribute.String("http.route", route),
					attribute.Int("http.response.status_code", rec.status),
				)
				if labels.SandboxID != "" {
					span.SetAttributes(attribute.String(AttrSandboxName, labels.SandboxID))
				}
				if labels.SandboxNamespace != "" {
					span.SetAttributes(attribute.String(AttrNamespace, labels.SandboxNamespace))
				}
			}()

			next.ServeHTTP(rec, r.WithContext(ctx))
		})
	}
}

func resolveRoutePattern(r *http.Request, fn RoutePatternFunc) string {
	if fn != nil {
		if route := fn(r); route != "" {
			return route
		}
	}
	return "unmatched"
}

// responseRecorder preserves streaming (Flush), WebSocket upgrades (Hijack),
// sendfile fast paths (ReadFrom), and HTTP/2 push (Push) while capturing the
// final HTTP status code.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if !r.wroteHeader {
		r.status = code
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	if !r.wroteHeader {
		r.status = http.StatusOK
		r.wroteHeader = true
	}
	return r.ResponseWriter.Write(b)
}

func (r *responseRecorder) ReadFrom(src io.Reader) (int64, error) {
	if rf, ok := r.ResponseWriter.(io.ReaderFrom); ok {
		n, err := rf.ReadFrom(src)
		if !r.wroteHeader {
			r.status = http.StatusOK
			r.wroteHeader = true
		}
		return n, err
	}
	return io.Copy(struct{ io.Writer }{r}, src)
}

func (r *responseRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := r.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, http.ErrNotSupported
}

func (r *responseRecorder) Push(target string, opts *http.PushOptions) error {
	if p, ok := r.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
