package aliyun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/ratelimit"
)

const (
	defaultTimeout    = 10 * time.Second
	defaultRateLimit  = 25
	defaultMaxRetries = 3
	maxResponseBytes  = 16 << 20
)

// APIError represents an Alibaba Cloud OpenAPI error response.
type APIError struct {
	Domain    string
	Action    string
	Code      string
	Message   string
	RequestID string
	HTTPCode  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("aliyun %s/%s error [%s] (http=%d, req=%s): %s",
		e.Domain, e.Action, e.Code, e.HTTPCode, e.RequestID, e.Message)
}

func (e *APIError) IsRetryable() bool {
	if e.HTTPCode == http.StatusTooManyRequests || e.HTTPCode >= 500 {
		return true
	}
	code := strings.ToLower(e.Code)
	return strings.Contains(code, "throttl") || strings.Contains(code, "flowcontrol") || strings.Contains(code, "internalerror")
}

func (e *APIError) IsUnauthorized() bool {
	return strings.HasPrefix(e.Code, "InvalidAccessKeyId") ||
		strings.HasPrefix(e.Code, "SignatureDoesNotMatch") ||
		strings.HasPrefix(e.Code, "Forbidden")
}

// Client executes signed Alibaba Cloud RPC OpenAPI requests using Go stdlib.
type Client struct {
	provider        CredentialProvider
	customEndpoints map[string]string
	maxRetries      int
	httpClient      *http.Client
	limiter         *ratelimit.Bucket
	nowFunc         func() time.Time
}

type ClientConfig struct {
	Provider        CredentialProvider
	CustomEndpoints map[string]string
	Timeout         time.Duration
	RateLimit       int
	MaxRetries      int
	HTTPClient      *http.Client
	NowFunc         func() time.Time
}

func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.Provider == nil {
		return nil, fmt.Errorf("aliyun: credential provider is required")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxRetries := cfg.MaxRetries
	if maxRetries <= 0 {
		maxRetries = defaultMaxRetries
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   5 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ForceAttemptHTTP2:   true,
				MaxIdleConns:        64,
				MaxIdleConnsPerHost: 32,
				IdleConnTimeout:     90 * time.Second,
			},
		}
	}
	nowFunc := cfg.NowFunc
	if nowFunc == nil {
		nowFunc = time.Now
	}
	endpoints := make(map[string]string, len(cfg.CustomEndpoints))
	for k, v := range cfg.CustomEndpoints {
		if strings.TrimSpace(v) != "" {
			endpoints[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
	}

	return &Client{
		provider:        cfg.Provider,
		customEndpoints: endpoints,
		maxRetries:      maxRetries,
		httpClient:      httpClient,
		limiter:         ratelimit.New(cfg.RateLimit),
		nowFunc:         nowFunc,
	}, nil
}

func (c *Client) Close() {
	c.limiter.Close()
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

// Call invokes an Alibaba Cloud RPC OpenAPI action and unmarshals the JSON body into out.
func (c *Client) Call(ctx context.Context, serviceKey, domain, version, action string, params map[string]string, out any) (int, error) {
	endpointURL := c.resolveURL(serviceKey, domain)
	attempts := 0
	var lastErr error

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			if err := ratelimit.SleepBackoff(ctx, attempt); err != nil {
				return attempts, err
			}
		}
		if err := c.limiter.Wait(ctx); err != nil {
			return attempts, err
		}
		creds, err := c.provider.Get(ctx)
		if err != nil {
			return attempts, err
		}
		form, err := BuildSignedForm(SignParams{
			Method:    http.MethodPost,
			Action:    action,
			Version:   version,
			Params:    params,
			Creds:     creds,
			Timestamp: c.nowFunc(),
		})
		if err != nil {
			return attempts, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, strings.NewReader(form))
		if err != nil {
			return attempts, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		attempts++
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("aliyun: %s/%s http call: %w", domain, action, err)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return attempts, err
			}
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("aliyun: read %s/%s response: %w", domain, action, readErr)
			continue
		}

		var errProbe struct {
			Code      string `json:"Code"`
			Message   string `json:"Message"`
			RequestID string `json:"RequestId"`
		}
		_ = json.Unmarshal(raw, &errProbe)

		// Aliyun CMS returns Code="200" on success; treat non-200 HTTP or non-empty non-200 Code as error.
		if resp.StatusCode != http.StatusOK || (errProbe.Code != "" && errProbe.Code != "200" && !strings.EqualFold(errProbe.Code, "Success")) {
			code := errProbe.Code
			if code == "" {
				code = fmt.Sprintf("HTTP%d", resp.StatusCode)
			}
			apiErr := &APIError{
				Domain:    domain,
				Action:    action,
				Code:      code,
				Message:   errProbe.Message,
				RequestID: errProbe.RequestID,
				HTTPCode:  resp.StatusCode,
			}
			lastErr = apiErr
			if apiErr.IsRetryable() {
				continue
			}
			return attempts, apiErr
		}

		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				return attempts, fmt.Errorf("aliyun: decode %s/%s body: %w", domain, action, err)
			}
		}
		return attempts, nil
	}
	return attempts, lastErr
}

func (c *Client) resolveURL(serviceKey, defaultDomain string) string {
	if custom, ok := c.customEndpoints[strings.ToLower(serviceKey)]; ok && custom != "" {
		return ensureScheme(custom)
	}
	if custom, ok := c.customEndpoints["default"]; ok && custom != "" {
		return ensureScheme(custom)
	}
	return ensureScheme(defaultDomain)
}

func ensureScheme(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return raw + "/"
	}
	return "https://" + raw + "/"
}
