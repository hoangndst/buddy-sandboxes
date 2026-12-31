package telemetry

import (
	"os"
	"strconv"
	"strings"
)

const (
	EnvServiceName      = "OTEL_SERVICE_NAME"
	EnvSDKDisabled      = "OTEL_SDK_DISABLED"
	EnvTracesExporter   = "OTEL_TRACES_EXPORTER"
	EnvOTLPEndpoint     = "OTEL_EXPORTER_OTLP_ENDPOINT"
	EnvOTLPInsecure     = "OTEL_EXPORTER_OTLP_INSECURE"
	EnvTracesSamplerArg = "OTEL_TRACES_SAMPLER_ARG"
	EnvLogFormat        = "BUDDY_LOG_FORMAT"
	EnvLogLevel         = "BUDDY_LOG_LEVEL"
)

// Config controls OpenTelemetry tracing export and structured logging defaults.
type Config struct {
	ServiceName      string
	SDKDisabled      bool
	TracesExporter   string
	OTLPEndpoint     string
	OTLPInsecure     bool
	TracesSamplerArg float64
	LogFormat        string
	LogLevel         string
}

// Enabled reports whether an OTLP trace exporter endpoint is configured and not disabled.
func (c Config) Enabled() bool {
	if c.SDKDisabled || strings.EqualFold(strings.TrimSpace(c.TracesExporter), "none") {
		return false
	}
	return strings.TrimSpace(c.OTLPEndpoint) != ""
}

// LoadConfigFromEnv reads standard OpenTelemetry and logging settings from env.
func LoadConfigFromEnv(defaultServiceName string) Config {
	serviceName := strings.TrimSpace(os.Getenv(EnvServiceName))
	if serviceName == "" {
		serviceName = strings.TrimSpace(defaultServiceName)
	}
	endpoint := strings.TrimSpace(os.Getenv(EnvOTLPEndpoint))
	insecure := parseEnvBool(EnvOTLPInsecure, strings.HasPrefix(endpoint, "http://"))
	sampleRatio := 1.0
	if raw := strings.TrimSpace(os.Getenv(EnvTracesSamplerArg)); raw != "" {
		if v, err := strconv.ParseFloat(raw, 64); err == nil && v >= 0 && v <= 1 {
			sampleRatio = v
		}
	}
	logFormat := strings.ToLower(strings.TrimSpace(os.Getenv(EnvLogFormat)))
	if logFormat != "text" {
		logFormat = "json"
	}
	logLevel := strings.ToLower(strings.TrimSpace(os.Getenv(EnvLogLevel)))
	if logLevel == "" {
		logLevel = "info"
	}
	return Config{
		ServiceName:      serviceName,
		SDKDisabled:      parseEnvBool(EnvSDKDisabled, false),
		TracesExporter:   strings.TrimSpace(os.Getenv(EnvTracesExporter)),
		OTLPEndpoint:     endpoint,
		OTLPInsecure:     insecure,
		TracesSamplerArg: sampleRatio,
		LogFormat:        logFormat,
		LogLevel:         logLevel,
	}
}

func parseEnvBool(name string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return v
}
