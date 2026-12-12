package sbx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	minimumDevicePollInterval = time.Second
	maximumDevicePollInterval = time.Minute
	maximumDeviceLifetime     = 15 * time.Minute
)

type deviceAuthorizationResponse struct {
	DeviceCode      string    `json:"deviceCode"`
	UserCode        string    `json:"userCode"`
	VerificationURI string    `json:"verificationUri"`
	ExpiresAt       time.Time `json:"expiresAt"`
	Interval        int       `json:"interval"`
}

type devicePollResponse struct {
	Status    string    `json:"status"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"tokenExpiresAt"`
	Interval  int       `json:"interval"`
}

func runDeviceLogin(ctx context.Context, endpoint, clientLabel string, output io.Writer) (string, time.Time, error) {
	base, err := parseDeviceEndpoint(endpoint)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("invalid gateway endpoint")
	}
	httpClient := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	authorization, verificationURI, err := startDeviceAuthorization(ctx, httpClient, base, clientLabel)
	if err != nil {
		return "", time.Time{}, err
	}
	if _, err := fmt.Fprintf(output, "Open %s\nEnter code: %s\nWaiting for approval...\n",
		verificationURI, authorization.UserCode); err != nil {
		return "", time.Time{}, err
	}
	return pollDeviceAuthorization(ctx, httpClient, base, authorization)
}

func parseDeviceEndpoint(endpoint string) (*url.URL, error) {
	base, err := url.Parse(strings.TrimRight(endpoint, "/"))
	if err != nil || base.Host == "" ||
		(base.Scheme != "https" && !(base.Scheme == "http" && isLoopbackHost(base.Hostname()))) ||
		base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("invalid endpoint")
	}
	base.Path = strings.TrimRight(base.Path, "/")
	return base, nil
}

func startDeviceAuthorization(
	ctx context.Context, httpClient *http.Client, base *url.URL, clientLabel string,
) (deviceAuthorizationResponse, string, error) {
	var authorization deviceAuthorizationResponse
	if err := postDeviceJSON(ctx, httpClient, base, "/api/v1/auth/device/authorizations",
		map[string]string{"clientLabel": clientLabel}, &authorization); err != nil {
		return deviceAuthorizationResponse{}, "", fmt.Errorf("start browser authorization: %w", err)
	}
	now := time.Now()
	if authorization.DeviceCode == "" || authorization.UserCode == "" ||
		authorization.Interval < 1 || authorization.Interval > int(maximumDevicePollInterval/time.Second) ||
		!authorization.ExpiresAt.After(now) || authorization.ExpiresAt.After(now.Add(maximumDeviceLifetime)) {
		return deviceAuthorizationResponse{}, "", fmt.Errorf("gateway returned an invalid device authorization")
	}
	verificationURI, err := validateDeviceVerificationURI(authorization.VerificationURI, authorization.UserCode)
	if err != nil {
		return deviceAuthorizationResponse{}, "", fmt.Errorf("gateway returned an invalid verification URL: %w", err)
	}
	return authorization, verificationURI, nil
}

func pollDeviceAuthorization(
	ctx context.Context, httpClient *http.Client, base *url.URL, authorization deviceAuthorizationResponse,
) (string, time.Time, error) {
	interval := time.Duration(authorization.Interval) * time.Second
	for {
		remaining := time.Until(authorization.ExpiresAt)
		if remaining <= 0 {
			return "", time.Time{}, fmt.Errorf("device authorization expired")
		}
		delay := min(interval, remaining)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return "", time.Time{}, ctx.Err()
		case <-timer.C:
		}
		var poll devicePollResponse
		if err := postDeviceJSON(ctx, httpClient, base, "/api/v1/auth/device/token",
			map[string]string{"deviceCode": authorization.DeviceCode}, &poll); err != nil {
			var rateLimit *deviceRateLimitError
			if errors.As(err, &rateLimit) {
				interval = min(maximumDevicePollInterval, max(interval, rateLimit.retryAfter))
				continue
			}
			return "", time.Time{}, fmt.Errorf("poll browser authorization: %w", err)
		}
		switch poll.Status {
		case "pending":
		case "slow_down":
			if poll.Interval > 0 {
				interval = devicePollInterval(poll.Interval)
			} else {
				interval = min(maximumDevicePollInterval, interval+5*time.Second)
			}
		case "denied":
			return "", time.Time{}, fmt.Errorf("browser authorization was denied")
		case "expired":
			return "", time.Time{}, fmt.Errorf("device authorization expired")
		case "approved":
			if poll.Token == "" || poll.ExpiresAt.IsZero() {
				return "", time.Time{}, fmt.Errorf("gateway returned an incomplete CLI credential")
			}
			return poll.Token, poll.ExpiresAt, nil
		default:
			return "", time.Time{}, fmt.Errorf("gateway returned an unknown device authorization status")
		}
	}
}

func devicePollInterval(seconds int) time.Duration {
	if seconds < 1 {
		return minimumDevicePollInterval
	}
	if seconds > int(maximumDevicePollInterval/time.Second) {
		return maximumDevicePollInterval
	}
	return time.Duration(seconds) * time.Second
}

func validateDeviceVerificationURI(raw, expectedUserCode string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return "", fmt.Errorf("URL is malformed")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return "", fmt.Errorf("URL must use HTTPS or loopback HTTP")
	}
	query := u.Query()
	if len(query) != 1 || len(query["user_code"]) != 1 || query.Get("user_code") != expectedUserCode {
		return "", fmt.Errorf("URL does not contain the issued user code")
	}
	return u.String(), nil
}

type deviceRateLimitError struct{ retryAfter time.Duration }

func (e *deviceRateLimitError) Error() string { return "gateway rate limited device authorization" }

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func postDeviceJSON(
	ctx context.Context,
	httpClient *http.Client,
	base *url.URL,
	path string,
	request, response any,
) error {
	body, err := json.Marshal(request)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}
	requestURL := *base
	requestURL.Path += path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, requestURL.String(), bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("send request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			retryAfter := 5 * time.Second
			if seconds, parseErr := strconv.Atoi(resp.Header.Get("Retry-After")); parseErr == nil && seconds > 0 {
				retryAfter = devicePollInterval(seconds)
			}
			return &deviceRateLimitError{retryAfter: retryAfter}
		}
		return fmt.Errorf("gateway returned status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<10)).Decode(response); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}
