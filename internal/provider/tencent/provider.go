package tencent

import (
	"context"
	"net/http"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/discovery"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/monitor"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/tc3"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

// Config configures the Tencent Cloud provider driver.
type Config struct {
	SecretID            string
	SecretKey           string
	Token               string
	UseCVMRole          bool
	CVMRoleName         string
	DefaultRegion       string
	UseInternalEndpoint bool
	CustomEndpoints     map[string]string
	Timeout             time.Duration
	RateLimit           int
	MaxRetries          int
	DiscoveryCacheTTL   time.Duration
}

// Provider implements provider.Provider for Tencent Cloud (GetMonitorData + TC3-HMAC-SHA256).
type Provider struct {
	tcClient   *tc3.Client
	monClient  *monitor.Client
	discoverer *discovery.Discoverer
}

// New creates a Tencent Cloud provider driver.
func New(cfg Config) (*Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	var credProvider tc3.CredentialProvider
	if cfg.UseCVMRole {
		credProvider = tc3.NewCVMRoleCredentialProvider(cfg.CVMRoleName, &http.Client{Timeout: timeout})
	} else {
		credProvider = tc3.StaticCredentialProvider{
			Creds: tc3.Credentials{
				SecretID:  cfg.SecretID,
				SecretKey: cfg.SecretKey,
				Token:     cfg.Token,
			},
		}
	}

	tcClient, err := tc3.NewClient(tc3.ClientConfig{
		Provider:            credProvider,
		Region:              cfg.DefaultRegion,
		UseInternalEndpoint: cfg.UseInternalEndpoint,
		CustomEndpoints:     cfg.CustomEndpoints,
		Timeout:             timeout,
		RateLimit:           cfg.RateLimit,
		MaxRetries:          cfg.MaxRetries,
	})
	if err != nil {
		return nil, err
	}

	return &Provider{
		tcClient:   tcClient,
		monClient:  monitor.New(tcClient),
		discoverer: discovery.New(tcClient, cfg.DiscoveryCacheTTL),
	}, nil
}

func (p *Provider) Cloud() string         { return "tencent" }
func (p *Provider) DefaultBatchSize() int { return monitor.DefaultBatchSize }
func (p *Provider) Close()                { p.tcClient.Close() }

func (p *Provider) Discover(ctx context.Context, service, region string) ([]types.ServiceTarget, int, error) {
	return p.discoverer.Discover(ctx, service, region)
}

func (p *Provider) FetchBatch(ctx context.Context, q provider.BatchQueryParams) (map[string]types.PointValue, int, error) {
	return p.monClient.FetchBatch(ctx, monitor.BatchQueryParams{
		Region:         q.Region,
		Namespace:      q.Namespace,
		MetricName:     q.MetricName,
		Period:         q.Period,
		StartTime:      q.StartTime,
		EndTime:        q.EndTime,
		Items:          q.Items,
		Order:          q.Order,
		BatchSize:      q.BatchSize,
		FallbackSingle: q.FallbackSingle,
	})
}
