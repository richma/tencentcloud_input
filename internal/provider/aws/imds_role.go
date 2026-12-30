package aws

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
	defaultIMDSBaseURL = "http://169.254.169.254"
	imdsRefreshSkew    = 5 * time.Minute
)

// CredentialProvider dynamically resolves AWS credentials.
type CredentialProvider interface {
	Get(ctx context.Context) (Credentials, error)
}

// StaticCredentialProvider serves fixed IAM AccessKey credentials.
type StaticCredentialProvider struct {
	Creds Credentials
}

func (s StaticCredentialProvider) Get(_ context.Context) (Credentials, error) {
	if s.Creds.AccessKeyID == "" || s.Creds.SecretAccessKey == "" {
		return Credentials{}, fmt.Errorf("aws: access_key_id or secret_access_key is empty")
	}
	return s.Creds, nil
}

// EC2RoleCredentialProvider fetches temporary STS credentials via EC2 IMDSv2
// (falling back to IMDSv1 if token endpoint is unavailable), enabling zero-secret
// deployment on EC2 instances.
type EC2RoleCredentialProvider struct {
	baseURL    string
	roleName   string
	httpClient *http.Client

	mu        sync.RWMutex
	cached    Credentials
	expiresAt time.Time
}

type imdsCredsResp struct {
	Code            string `json:"Code"`
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	Token           string `json:"Token"`
	Expiration      string `json:"Expiration"`
}

func NewEC2RoleCredentialProvider(roleName string, httpClient *http.Client) *EC2RoleCredentialProvider {
	return NewEC2RoleCredentialProviderWithURL(defaultIMDSBaseURL, roleName, httpClient)
}

func NewEC2RoleCredentialProviderWithURL(baseURL, roleName string, httpClient *http.Client) *EC2RoleCredentialProvider {
	if baseURL == "" {
		baseURL = defaultIMDSBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	return &EC2RoleCredentialProvider{
		baseURL:    strings.TrimRight(baseURL, "/"),
		roleName:   strings.TrimSpace(roleName),
		httpClient: httpClient,
	}
}

func (p *EC2RoleCredentialProvider) Get(ctx context.Context) (Credentials, error) {
	p.mu.RLock()
	if p.cached.AccessKeyID != "" && time.Now().Add(imdsRefreshSkew).Before(p.expiresAt) {
		c := p.cached
		p.mu.RUnlock()
		return c, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cached.AccessKeyID != "" && time.Now().Add(imdsRefreshSkew).Before(p.expiresAt) {
		return p.cached, nil
	}

	token := p.fetchIMDSv2Token(ctx)
	role := p.roleName
	if role == "" {
		raw, err := p.fetchMetadata(ctx, "/latest/meta-data/iam/security-credentials/", token)
		if err != nil {
			return Credentials{}, fmt.Errorf("aws: discover ec2 iam role: %w", err)
		}
		fields := strings.Fields(raw)
		if len(fields) == 0 {
			return Credentials{}, fmt.Errorf("aws: no IAM role attached to EC2 instance")
		}
		role = fields[0]
		p.roleName = role
	}

	raw, err := p.fetchMetadata(ctx, "/latest/meta-data/iam/security-credentials/"+role, token)
	if err != nil {
		return Credentials{}, fmt.Errorf("aws: fetch ec2 iam role %q: %w", role, err)
	}
	var resp imdsCredsResp
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return Credentials{}, fmt.Errorf("aws: decode imds response: %w", err)
	}
	if resp.Code != "" && !strings.EqualFold(resp.Code, "Success") {
		return Credentials{}, fmt.Errorf("aws: imds returned code %q", resp.Code)
	}
	if resp.AccessKeyID == "" || resp.SecretAccessKey == "" {
		return Credentials{}, fmt.Errorf("aws: imds returned empty credentials")
	}
	exp := time.Now().Add(30 * time.Minute)
	if resp.Expiration != "" {
		if parsed, err := time.Parse(time.RFC3339, resp.Expiration); err == nil {
			exp = parsed
		}
	}
	p.cached = Credentials{
		AccessKeyID:     resp.AccessKeyID,
		SecretAccessKey: resp.SecretAccessKey,
		SessionToken:    resp.Token,
	}
	p.expiresAt = exp
	return p.cached, nil
}

func (p *EC2RoleCredentialProvider) fetchIMDSv2Token(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.baseURL+"/latest/api/token", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (p *EC2RoleCredentialProvider) fetchMetadata(ctx context.Context, path, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+path, nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.Header.Set("X-aws-ec2-metadata-token", token)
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
		return "", fmt.Errorf("imds status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return strings.TrimSpace(string(body)), nil
}
