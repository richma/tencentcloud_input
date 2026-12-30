package tc3

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultTimeout    = 10 * time.Second
	defaultRateLimit  = 15 // Below Tencent Cloud Monitor's 20 req/s default limit
	defaultMaxRetries = 3
	maxResponseBytes  = 16 << 20 // 16 MiB safety cap
)

// APIError represents an application-level error returned inside Tencent Cloud's
// standard JSON envelope {"Response":{"Error":{"Code":"...","Message":"..."}}}.
type APIError struct {
	Service   string
	Action    string
	Code      string
	Message   string
	RequestID string
	HTTPCode  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("tencentcloud %s/%s error [%s] (http=%d, req=%s): %s",
		e.Service, e.Action, e.Code, e.HTTPCode, e.RequestID, e.Message)
}

// IsRetryable reports whether the error is transient (throttling or server error).
func (e *APIError) IsRetryable() bool {
	if e.HTTPCode == http.StatusTooManyRequests || e.HTTPCode >= 500 {
		return true
	}
	if strings.HasPrefix(e.Code, "RequestLimitExceeded") ||
		strings.HasPrefix(e.Code, "InternalError") ||
		strings.HasPrefix(e.Code, "LimitExceeded") {
		return true
	}
	return false
}

// IsUnauthorized reports whether the error indicates a CAM permission or auth issue.
func (e *APIError) IsUnauthorized() bool {
	return strings.HasPrefix(e.Code, "AuthFailure") ||
		strings.HasPrefix(e.Code, "UnauthorizedOperation")
}

// ClientConfig configures the zero-SDK Tencent Cloud API v3 HTTP client.
type ClientConfig struct {
	Provider            CredentialProvider
	Region              string
	UseInternalEndpoint bool
	// CustomEndpoints optionally maps service name (e.g. "monitor", "cvm") to a
	// custom host or scheme+host (useful for private proxies or unit tests).
	CustomEndpoints map[string]string
	Timeout         time.Duration
	RateLimit       int // max requests per second across this client (<=0 disables limiting)
	MaxRetries      int
	HTTPClient      *http.Client
	NowFunc         func() time.Time
}

// Client performs signed TC3-HMAC-SHA256 JSON RPC calls with connection pooling,
// smooth rate limiting, and retry with exponential backoff.
type Client struct {
	provider            CredentialProvider
	region              string
	useInternalEndpoint bool
	customEndpoints     map[string]string
	maxRetries          int
	httpClient          *http.Client
	nowFunc             func() time.Time

	limiter  *tokenBucket
	reqCount atomic.Int64
}

type apiEnvelope struct {
	Response json.RawMessage `json:"Response"`
}

type apiErrorProbe struct {
	RequestID string `json:"RequestId"`
	Error     *struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	} `json:"Error"`
}

// NewClient constructs a production-ready Tencent Cloud API v3 client.
func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.Provider == nil {
		return nil, fmt.Errorf("tc3: credential provider is required")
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
		transport := &http.Transport{
			Proxy: http.ProxyFromEnvironment,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          64,
			MaxIdleConnsPerHost:   32,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ExpectContinueTimeout: 1 * time.Second,
		}
		httpClient = &http.Client{
			Timeout:   timeout,
			Transport: transport,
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

	var lim *tokenBucket
	if cfg.RateLimit > 0 {
		lim = newTokenBucket(cfg.RateLimit)
	}

	return &Client{
		provider:            cfg.Provider,
		region:              strings.TrimSpace(cfg.Region),
		useInternalEndpoint: cfg.UseInternalEndpoint,
		customEndpoints:     endpoints,
		maxRetries:          maxRetries,
		httpClient:          httpClient,
		nowFunc:             nowFunc,
		limiter:             lim,
	}, nil
}

// Region returns the default region configured on this client.
func (c *Client) Region() string {
	return c.region
}

// TotalRequests returns the cumulative number of HTTP attempts issued by this client.
func (c *Client) TotalRequests() int64 {
	return c.reqCount.Load()
}

// Close releases background rate limiter goroutines and idle HTTP connections.
func (c *Client) Close() {
	if c.limiter != nil {
		c.limiter.Close()
	}
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
}

// Call executes a Tencent Cloud API v3 POST action and unmarshals the inner
// "Response" object into out (if non-nil). It returns the number of HTTP attempts
// made for self-observability accounting.
func (c *Client) Call(ctx context.Context, service, version, action string, reqBody any, out any) (int, error) {
	return c.CallWithRegion(ctx, service, version, action, c.region, reqBody, out)
}

// CallWithRegion executes a Tencent Cloud API v3 action targeting an explicit region.
func (c *Client) CallWithRegion(ctx context.Context, service, version, action, region string, reqBody any, out any) (int, error) {
	var payload []byte
	var err error
	if reqBody == nil {
		payload = []byte("{}")
	} else {
		payload, err = json.Marshal(reqBody)
		if err != nil {
			return 0, fmt.Errorf("tc3: marshal %s/%s request: %w", service, action, err)
		}
	}

	scheme, host := c.resolveEndpoint(service)
	endpointURL := scheme + "://" + host + "/"

	attempts := 0
	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			if err := sleepWithBackoff(ctx, attempt); err != nil {
				return attempts, err
			}
		}

		if c.limiter != nil {
			if err := c.limiter.Wait(ctx); err != nil {
				return attempts, err
			}
		}

		creds, err := c.provider.Get(ctx)
		if err != nil {
			return attempts, err
		}

		headers, err := SignRequest(SignParams{
			Service:   service,
			Host:      host,
			Action:    action,
			Version:   version,
			Region:    region,
			Payload:   payload,
			Timestamp: c.nowFunc(),
			Creds:     creds,
		})
		if err != nil {
			return attempts, err
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
		if err != nil {
			return attempts, err
		}
		req.Header = headers
		req.Host = host

		attempts++
		c.reqCount.Add(1)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("tc3: %s/%s http call: %w", service, action, err)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return attempts, err
			}
			continue
		}

		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("tc3: read %s/%s response: %w", service, action, readErr)
			continue
		}

		if resp.StatusCode != http.StatusOK {
			apiErr := &APIError{
				Service:  service,
				Action:   action,
				Code:     fmt.Sprintf("HTTP%d", resp.StatusCode),
				Message:  strings.TrimSpace(string(raw)),
				HTTPCode: resp.StatusCode,
			}
			lastErr = apiErr
			if apiErr.IsRetryable() {
				continue
			}
			return attempts, apiErr
		}

		var env apiEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return attempts, fmt.Errorf("tc3: decode %s/%s envelope: %w", service, action, err)
		}
		if len(env.Response) == 0 {
			return attempts, fmt.Errorf("tc3: empty Response field for %s/%s", service, action)
		}

		var probe apiErrorProbe
		if err := json.Unmarshal(env.Response, &probe); err == nil && probe.Error != nil {
			apiErr := &APIError{
				Service:   service,
				Action:    action,
				Code:      probe.Error.Code,
				Message:   probe.Error.Message,
				RequestID: probe.RequestID,
				HTTPCode:  resp.StatusCode,
			}
			lastErr = apiErr
			if apiErr.IsRetryable() {
				continue
			}
			return attempts, apiErr
		}

		if out != nil {
			if err := json.Unmarshal(env.Response, out); err != nil {
				return attempts, fmt.Errorf("tc3: decode %s/%s response body: %w", service, action, err)
			}
		}
		return attempts, nil
	}

	return attempts, lastErr
}

func (c *Client) resolveEndpoint(service string) (scheme, host string) {
	svc := strings.ToLower(strings.TrimSpace(service))
	if custom, ok := c.customEndpoints[svc]; ok && custom != "" {
		return splitSchemeHost(custom)
	}
	if c.useInternalEndpoint {
		return "https", fmt.Sprintf("%s.internal.tencentcloudapi.com", svc)
	}
	return "https", fmt.Sprintf("%s.tencentcloudapi.com", svc)
}

func splitSchemeHost(raw string) (scheme, host string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasPrefix(raw, "http://") {
		return "http", strings.TrimPrefix(raw, "http://")
	}
	if strings.HasPrefix(raw, "https://") {
		return "https", strings.TrimPrefix(raw, "https://")
	}
	return "https", raw
}

func sleepWithBackoff(ctx context.Context, attempt int) error {
	// 250ms, 500ms, 1000ms + up to 200ms jitter
	base := 250 * time.Millisecond << uint(attempt-1)
	if base > 3*time.Second {
		base = 3 * time.Second
	}
	jitter := time.Duration(rand.Intn(200)) * time.Millisecond
	t := time.NewTimer(base + jitter)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// tokenBucket implements a leak-free, context-aware smooth rate limiter.
type tokenBucket struct {
	tokens chan struct{}
	stop   chan struct{}
	once   sync.Once
}

func newTokenBucket(qps int) *tokenBucket {
	if qps <= 0 {
		qps = defaultRateLimit
	}
	interval := time.Second / time.Duration(qps)
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	// Small burst (up to qps, capped at 5) avoids stalling the first batch while
	// preventing sudden QPS spikes against Tencent Cloud's 20 req/s cap.
	burst := qps
	if burst > 5 {
		burst = 5
	}
	tb := &tokenBucket{
		tokens: make(chan struct{}, burst),
		stop:   make(chan struct{}),
	}
	for i := 0; i < burst; i++ {
		tb.tokens <- struct{}{}
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-tb.stop:
				return
			case <-ticker.C:
				select {
				case tb.tokens <- struct{}{}:
				default:
				}
			}
		}
	}()
	return tb
}

func (tb *tokenBucket) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-tb.stop:
		return context.Canceled
	case <-tb.tokens:
		return nil
	}
}

func (tb *tokenBucket) Close() {
	tb.once.Do(func() {
		close(tb.stop)
	})
}
