package aliyun

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultECSMetadataBaseURL = "http://100.100.100.200/latest/meta-data/ram/security-credentials/"
	ecsRoleRefreshSkew        = 5 * time.Minute
)

// CredentialProvider dynamically resolves Alibaba Cloud credentials.
type CredentialProvider interface {
	Get(ctx context.Context) (Credentials, error)
}

// StaticCredentialProvider returns fixed AccessKey credentials.
type StaticCredentialProvider struct {
	Creds Credentials
}

func (s StaticCredentialProvider) Get(_ context.Context) (Credentials, error) {
	if s.Creds.AccessKeyID == "" || s.Creds.AccessKeySecret == "" {
		return Credentials{}, fmt.Errorf("aliyun: access_key_id or access_key_secret is empty")
	}
	return s.Creds, nil
}

// ECSRoleCredentialProvider fetches and refreshes STS credentials from Alibaba Cloud
// ECS instance metadata for zero-secret deployment on ECS hosts.
type ECSRoleCredentialProvider struct {
	baseURL    string
	roleName   string
	httpClient *http.Client

	mu        sync.RWMutex
	cached    Credentials
	expiresAt time.Time
}

type ecsRoleResponse struct {
	AccessKeyID     string `json:"AccessKeyId"`
	AccessKeySecret string `json:"AccessKeySecret"`
	SecurityToken   string `json:"SecurityToken"`
	Expiration      string `json:"Expiration"`
	Code            string `json:"Code"`
}

func NewECSRoleCredentialProvider(roleName string, httpClient *http.Client) *ECSRoleCredentialProvider {
	return NewECSRoleCredentialProviderWithURL(defaultECSMetadataBaseURL, roleName, httpClient)
}

func NewECSRoleCredentialProviderWithURL(baseURL, roleName string, httpClient *http.Client) *ECSRoleCredentialProvider {
	if baseURL == "" {
		baseURL = defaultECSMetadataBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	return &ECSRoleCredentialProvider{
		baseURL:    baseURL,
		roleName:   strings.TrimSpace(roleName),
		httpClient: httpClient,
	}
}

func (p *ECSRoleCredentialProvider) Get(ctx context.Context) (Credentials, error) {
	p.mu.RLock()
	if p.cached.AccessKeyID != "" && time.Now().Add(ecsRoleRefreshSkew).Before(p.expiresAt) {
		c := p.cached
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached.AccessKeyID != "" && time.Now().Add(ecsRoleRefreshSkew).Before(p.expiresAt) {
		return p.cached, nil
	}

	role := p.roleName
	if role == "" {
		raw, err := p.fetchText(ctx, p.baseURL)
		if err != nil {
			return Credentials{}, fmt.Errorf("aliyun: discover ecs ram role: %w", err)
		}
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			return Credentials{}, fmt.Errorf("aliyun: no RAM role attached to ECS instance")
		}
		role = fields[0]
		p.roleName = role
	}

	raw, err := p.fetchText(ctx, p.baseURL+role)
	if err != nil {
		return Credentials{}, fmt.Errorf("aliyun: fetch ecs ram role %q: %w", role, err)
	}
	var resp ecsRoleResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return Credentials{}, fmt.Errorf("aliyun: decode ecs role response: %w", err)
	}
	if resp.Code != "" && !strings.EqualFold(resp.Code, "Success") {
		return Credentials{}, fmt.Errorf("aliyun: ecs metadata returned code %q", resp.Code)
	}
	if resp.AccessKeyID == "" || resp.AccessKeySecret == "" {
		return Credentials{}, fmt.Errorf("aliyun: ecs metadata returned empty credentials")
	}

	exp := time.Now().Add(30 * time.Minute)
	if resp.Expiration != "" {
		if parsed, err := time.Parse(time.RFC3339, resp.Expiration); err == nil {
			exp = parsed
		}
	}
	p.cached = Credentials{
		AccessKeyID:     resp.AccessKeyID,
		AccessKeySecret: resp.AccessKeySecret,
		SecurityToken:   resp.SecurityToken,
	}
	p.expiresAt = exp
	return p.cached, nil
}

func (p *ECSRoleCredentialProvider) fetchText(ctx context.Context, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("metadata status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return strings.TrimSpace(string(body)), nil
}
