package aws

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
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

// APIError represents an AWS XML or JSON error response.
type APIError struct {
	Service  string
	Action   string
	Code     string
	Message  string
	HTTPCode int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("aws %s/%s error [%s] (http=%d): %s",
		e.Service, e.Action, e.Code, e.HTTPCode, e.Message)
}

func (e *APIError) IsRetryable() bool {
	if e.HTTPCode == http.StatusTooManyRequests || e.HTTPCode >= 500 {
		return true
	}
	code := strings.ToLower(e.Code)
	return strings.Contains(code, "throttl") || strings.Contains(code, "requestlimitexceeded") || strings.Contains(code, "serviceunavailable")
}

func (e *APIError) IsUnauthorized() bool {
	code := strings.ToLower(e.Code)
	return strings.Contains(code, "invalidclienttokenid") ||
		strings.Contains(code, "signaturedoesnotmatch") ||
		strings.Contains(code, "accessdenied") ||
		strings.Contains(code, "unauthorized")
}

// Client executes SigV4-signed AWS Query, REST-XML, REST-JSON, and JSON-RPC 1.1 calls.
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
		return nil, fmt.Errorf("aws: credential provider is required")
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

// DoQuery executes an AWS Query protocol POST (form-encoded body, XML response),
// used by CloudWatch, EC2, RDS, ElastiCache, and ELBv2.
func (c *Client) DoQuery(ctx context.Context, service, region, host, action string, form url.Values, outXML any) (int, error) {
	payload := []byte(form.Encode())
	headers := http.Header{
		"Content-Type": []string{"application/x-www-form-urlencoded; charset=utf-8"},
	}
	raw, attempts, err := c.doSigned(ctx, http.MethodPost, service, region, host, "/", nil, payload, headers, action)
	if err != nil {
		return attempts, err
	}
	if outXML != nil {
		if err := xml.Unmarshal(raw, outXML); err != nil {
			return attempts, fmt.Errorf("aws: decode %s/%s xml: %w", service, action, err)
		}
	}
	return attempts, nil
}

// DoRESTJSON executes an AWS REST-JSON GET request (used by MSK and Lambda).
func (c *Client) DoRESTJSON(ctx context.Context, service, region, host, path string, query url.Values, action string, outJSON any) (int, error) {
	raw, attempts, err := c.doSigned(ctx, http.MethodGet, service, region, host, path, query, nil, nil, action)
	if err != nil {
		return attempts, err
	}
	if outJSON != nil {
		if err := json.Unmarshal(raw, outJSON); err != nil {
			return attempts, fmt.Errorf("aws: decode %s/%s json: %w", service, action, err)
		}
	}
	return attempts, nil
}

// DoRESTXML executes an AWS REST-XML GET request (used by CloudFront).
func (c *Client) DoRESTXML(ctx context.Context, service, region, host, path string, query url.Values, action string, outXML any) (int, error) {
	raw, attempts, err := c.doSigned(ctx, http.MethodGet, service, region, host, path, query, nil, nil, action)
	if err != nil {
		return attempts, err
	}
	if outXML != nil {
		if err := xml.Unmarshal(raw, outXML); err != nil {
			return attempts, fmt.Errorf("aws: decode %s/%s xml: %w", service, action, err)
		}
	}
	return attempts, nil
}

// DoJSONRPC executes an AWS JSON-RPC 1.1 POST request with X-Amz-Target
// (used by Global Accelerator).
func (c *Client) DoJSONRPC(ctx context.Context, service, region, host, target string, body any, outJSON any) (int, error) {
	var payload []byte
	var err error
	if body == nil {
		payload = []byte("{}")
	} else {
		payload, err = json.Marshal(body)
		if err != nil {
			return 0, err
		}
	}
	headers := http.Header{
		"Content-Type": []string{"application/x-amz-json-1.1"},
		"X-Amz-Target": []string{target},
	}
	raw, attempts, err := c.doSigned(ctx, http.MethodPost, service, region, host, "/", nil, payload, headers, target)
	if err != nil {
		return attempts, err
	}
	if outJSON != nil {
		if err := json.Unmarshal(raw, outJSON); err != nil {
			return attempts, fmt.Errorf("aws: decode %s/%s json: %w", service, target, err)
		}
	}
	return attempts, nil
}

func (c *Client) doSigned(
	ctx context.Context,
	method, service, region, defaultHost, path string,
	query url.Values,
	payload []byte,
	extraHeaders http.Header,
	action string,
) ([]byte, int, error) {
	scheme, host := c.resolveEndpoint(service, defaultHost)
	u := &url.URL{
		Scheme:   scheme,
		Host:     host,
		Path:     path,
		RawQuery: query.Encode(),
	}

	attempts := 0
	var lastErr error
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		if attempt > 0 {
			if err := ratelimit.SleepBackoff(ctx, attempt); err != nil {
				return nil, attempts, err
			}
		}
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, attempts, err
		}
		creds, err := c.provider.Get(ctx)
		if err != nil {
			return nil, attempts, err
		}

		req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(payload))
		if err != nil {
			return nil, attempts, err
		}
		req.Host = host
		for k, vals := range extraHeaders {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		if err := SignRequest(req, payload, service, region, creds, c.nowFunc()); err != nil {
			return nil, attempts, err
		}

		attempts++
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("aws: %s/%s http call: %w", service, action, err)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, attempts, err
			}
			continue
		}
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
		_ = resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("aws: read %s/%s response: %w", service, action, readErr)
			continue
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return raw, attempts, nil
		}

		apiErr := parseAWSError(service, action, resp.StatusCode, raw)
		lastErr = apiErr
		if apiErr.IsRetryable() {
			continue
		}
		return nil, attempts, apiErr
	}
	return nil, attempts, lastErr
}

func (c *Client) resolveEndpoint(service, defaultHost string) (string, string) {
	if custom, ok := c.customEndpoints[strings.ToLower(service)]; ok && custom != "" {
		return splitSchemeHost(custom)
	}
	if custom, ok := c.customEndpoints["default"]; ok && custom != "" {
		return splitSchemeHost(custom)
	}
	return "https", defaultHost
}

func splitSchemeHost(raw string) (string, string) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if strings.HasPrefix(raw, "http://") {
		return "http", strings.TrimPrefix(raw, "http://")
	}
	if strings.HasPrefix(raw, "https://") {
		return "https", strings.TrimPrefix(raw, "https://")
	}
	return "https", raw
}

func parseAWSError(service, action string, status int, raw []byte) *APIError {
	var xmlErr struct {
		Error struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Error"`
		Errors struct {
			Error struct {
				Code    string `xml:"Code"`
				Message string `xml:"Message"`
			} `xml:"Error"`
		} `xml:"Errors"`
	}
	if err := xml.Unmarshal(raw, &xmlErr); err == nil {
		if xmlErr.Error.Code != "" {
			return &APIError{Service: service, Action: action, Code: xmlErr.Error.Code, Message: xmlErr.Error.Message, HTTPCode: status}
		}
		if xmlErr.Errors.Error.Code != "" {
			return &APIError{Service: service, Action: action, Code: xmlErr.Errors.Error.Code, Message: xmlErr.Errors.Error.Message, HTTPCode: status}
		}
	}
	var jsonErr struct {
		Type    string `json:"__type"`
		Code    string `json:"code"`
		Message string `json:"message"`
		MsgCap  string `json:"Message"`
	}
	if err := json.Unmarshal(raw, &jsonErr); err == nil && (jsonErr.Type != "" || jsonErr.Code != "") {
		code := jsonErr.Code
		if code == "" {
			code = jsonErr.Type
		}
		msg := jsonErr.Message
		if msg == "" {
			msg = jsonErr.MsgCap
		}
		return &APIError{Service: service, Action: action, Code: code, Message: msg, HTTPCode: status}
	}
	return &APIError{
		Service:  service,
		Action:   action,
		Code:     fmt.Sprintf("HTTP%d", status),
		Message:  strings.TrimSpace(string(raw)),
		HTTPCode: status,
	}
}
