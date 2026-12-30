package tc3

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
	defaultCVMMetadataBaseURL = "http://metadata.tencentyun.com/latest/meta-data/cam/security-credentials/"
	cvmRoleRefreshSkew        = 5 * time.Minute
)

// CredentialProvider resolves Tencent Cloud credentials dynamically.
type CredentialProvider interface {
	Get(ctx context.Context) (Credentials, error)
}

// StaticCredentialProvider serves fixed SecretID / SecretKey / optional Token.
type StaticCredentialProvider struct {
	Creds Credentials
}

// Get returns the static credentials.
func (s StaticCredentialProvider) Get(_ context.Context) (Credentials, error) {
	if s.Creds.SecretID == "" || s.Creds.SecretKey == "" {
		return Credentials{}, fmt.Errorf("tc3: static secret_id or secret_key is empty")
	}
	return s.Creds, nil
}

// CVMRoleCredentialProvider automatically fetches and refreshes STS temporary
// credentials from the Tencent Cloud CVM instance metadata service, enabling
// zero-secret deployment on cloud hosts with an attached read-only CAM role.
type CVMRoleCredentialProvider struct {
	baseURL    string
	roleName   string
	httpClient *http.Client

	mu        sync.RWMutex
	cached    Credentials
	expiresAt time.Time
}

type cvmRoleResponse struct {
	TmpSecretID  string `json:"TmpSecretId"`
	TmpSecretKey string `json:"TmpSecretKey"`
	Token        string `json:"Token"`
	ExpiredTime  int64  `json:"ExpiredTime"`
	Code         string `json:"Code"`
}

// NewCVMRoleCredentialProvider creates a provider backed by CVM metadata service.
// If roleName is empty, the attached role name is auto-discovered from metadata.
func NewCVMRoleCredentialProvider(roleName string, httpClient *http.Client) *CVMRoleCredentialProvider {
	return NewCVMRoleCredentialProviderWithURL(defaultCVMMetadataBaseURL, roleName, httpClient)
}

// NewCVMRoleCredentialProviderWithURL allows overriding the metadata base URL for tests.
func NewCVMRoleCredentialProviderWithURL(baseURL, roleName string, httpClient *http.Client) *CVMRoleCredentialProvider {
	if baseURL == "" {
		baseURL = defaultCVMMetadataBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	return &CVMRoleCredentialProvider{
		baseURL:    baseURL,
		roleName:   strings.TrimSpace(roleName),
		httpClient: httpClient,
	}
}

// Get returns cached STS credentials or refreshes them if missing or nearing expiry.
func (p *CVMRoleCredentialProvider) Get(ctx context.Context) (Credentials, error) {
	p.mu.RLock()
	if p.cached.SecretID != "" && time.Now().Add(cvmRoleRefreshSkew).Before(p.expiresAt) {
		creds := p.cached
		p.mu.RUnlock()
		return creds, nil
	}
	p.mu.RUnlock()

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.cached.SecretID != "" && time.Now().Add(cvmRoleRefreshSkew).Before(p.expiresAt) {
		return p.cached, nil
	}

	role := p.roleName
	if role == "" {
		discovered, err := p.fetchText(ctx, p.baseURL)
		if err != nil {
			return Credentials{}, fmt.Errorf("tc3: discover cvm cam role: %w", err)
		}
		lines := strings.Fields(discovered)
		if len(lines) == 0 {
			return Credentials{}, fmt.Errorf("tc3: no CAM role bound to this CVM instance")
		}
		role = lines[0]
		p.roleName = role
	}

	raw, err := p.fetchText(ctx, p.baseURL+role)
	if err != nil {
		return Credentials{}, fmt.Errorf("tc3: fetch cvm role %q credentials: %w", role, err)
	}

	var resp cvmRoleResponse
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		return Credentials{}, fmt.Errorf("tc3: decode cvm role response: %w", err)
	}
	if resp.Code != "" && !strings.EqualFold(resp.Code, "Success") {
		return Credentials{}, fmt.Errorf("tc3: cvm role metadata returned code %q", resp.Code)
	}
	if resp.TmpSecretID == "" || resp.TmpSecretKey == "" {
		return Credentials{}, fmt.Errorf("tc3: cvm role metadata returned empty credentials")
	}

	p.cached = Credentials{
		SecretID:  resp.TmpSecretID,
		SecretKey: resp.TmpSecretKey,
		Token:     resp.Token,
	}
	if resp.ExpiredTime > 0 {
		p.expiresAt = time.Unix(resp.ExpiredTime, 0)
	} else {
		p.expiresAt = time.Now().Add(30 * time.Minute)
	}
	return p.cached, nil
}

func (p *CVMRoleCredentialProvider) fetchText(ctx context.Context, url string) (string, error) {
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
