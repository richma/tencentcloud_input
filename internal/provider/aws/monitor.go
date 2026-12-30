package aws

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	defaultBatchSize = 500
	defaultCacheTTL  = 15 * time.Minute
)

// Config configures the AWS provider driver.
type Config struct {
	AccessKeyID       string
	SecretAccessKey   string
	SessionToken      string
	UseInstanceRole   bool
	RoleName          string
	CustomEndpoints   map[string]string
	Timeout           time.Duration
	RateLimit         int
	MaxRetries        int
	DiscoveryCacheTTL time.Duration
}

type cachedTargets struct {
	targets []types.ServiceTarget
	builtAt time.Time
}

// Provider implements provider.Provider for AWS (CloudWatch GetMetricData + SigV4).
type Provider struct {
	client   *Client
	cacheTTL time.Duration

	mu    sync.RWMutex
	cache map[string]*cachedTargets
}

// New creates an AWS provider driver.
func New(cfg Config) (*Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	var credProvider CredentialProvider
	if cfg.UseInstanceRole {
		credProvider = NewEC2RoleCredentialProvider(cfg.RoleName, &http.Client{Timeout: timeout})
	} else {
		credProvider = StaticCredentialProvider{
			Creds: Credentials{
				AccessKeyID:     cfg.AccessKeyID,
				SecretAccessKey: cfg.SecretAccessKey,
				SessionToken:    cfg.SessionToken,
			},
		}
	}
	rateLimit := cfg.RateLimit
	if rateLimit <= 0 {
		rateLimit = defaultRateLimit
	}
	client, err := NewClient(ClientConfig{
		Provider:        credProvider,
		CustomEndpoints: cfg.CustomEndpoints,
		Timeout:         timeout,
		RateLimit:       rateLimit,
		MaxRetries:      cfg.MaxRetries,
	})
	if err != nil {
		return nil, err
	}
	ttl := cfg.DiscoveryCacheTTL
	if ttl <= 0 {
		ttl = defaultCacheTTL
	}
	return &Provider{
		client:   client,
		cacheTTL: ttl,
		cache:    make(map[string]*cachedTargets),
	}, nil
}

func (p *Provider) Cloud() string         { return "aws" }
func (p *Provider) DefaultBatchSize() int { return defaultBatchSize }
func (p *Provider) Close()                { p.client.Close() }

// Discover resolves AWS resource targets with TTL caching and stale fallback.
func (p *Provider) Discover(ctx context.Context, service, region string) ([]types.ServiceTarget, int, error) {
	svc := strings.ToLower(strings.TrimSpace(service))
	reg := strings.TrimSpace(region)
	key := svc + "::" + reg

	p.mu.RLock()
	if e, ok := p.cache[key]; ok && time.Since(e.builtAt) < p.cacheTTL {
		out := cloneTargets(e.targets)
		p.mu.RUnlock()
		return out, 0, nil
	}
	p.mu.RUnlock()

	targets, reqs, err := p.fetchService(ctx, svc, reg)
	if err != nil {
		p.mu.RLock()
		if e, ok := p.cache[key]; ok && len(e.targets) > 0 {
			out := cloneTargets(e.targets)
			p.mu.RUnlock()
			return out, reqs, err
		}
		p.mu.RUnlock()
		return nil, reqs, err
	}

	p.mu.Lock()
	p.cache[key] = &cachedTargets{targets: targets, builtAt: time.Now()}
	p.mu.Unlock()
	return cloneTargets(targets), reqs, nil
}

// FetchBatch queries AWS CloudWatch GetMetricData in batches of up to 500 queries.
func (p *Provider) FetchBatch(ctx context.Context, q provider.BatchQueryParams) (map[string]types.PointValue, int, error) {
	if len(q.Items) == 0 {
		return nil, 0, nil
	}
	batchSize := q.BatchSize
	if batchSize <= 0 || batchSize > defaultBatchSize {
		batchSize = defaultBatchSize
	}
	period := q.Period
	if period <= 0 {
		period = 60
	}
	stat := strings.TrimSpace(q.Stat)
	if stat == "" {
		stat = "Average"
	}
	keys := q.Order
	if len(keys) == 0 {
		keys = make([]string, 0, len(q.Items))
		for k := range q.Items {
			keys = append(keys, k)
		}
	}

	result := make(map[string]types.PointValue, len(keys))
	totalReqs := 0
	var firstErr error

	for i := 0; i < len(keys); i += batchSize {
		end := i + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		chunkKeys := keys[i:end]
		chunkRes, n, err := p.fetchChunk(ctx, q.Region, q.Namespace, q.MetricName, stat, period, q.StartTime, q.EndTime, chunkKeys, q.Items)
		totalReqs += n
		if err == nil {
			for k, v := range chunkRes {
				result[k] = v
			}
			continue
		}
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if apiErr, ok := err.(*APIError); ok && apiErr.IsUnauthorized() {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if q.FallbackSingle && len(chunkKeys) > 1 {
			for _, sk := range chunkKeys {
				sRes, sn, serr := p.fetchChunk(ctx, q.Region, q.Namespace, q.MetricName, stat, period, q.StartTime, q.EndTime, []string{sk}, q.Items)
				totalReqs += sn
				if serr != nil {
					if firstErr == nil {
						firstErr = serr
					}
					if ctx.Err() != nil {
						break
					}
					continue
				}
				for k, v := range sRes {
					result[k] = v
				}
			}
			continue
		}
		if firstErr == nil {
			firstErr = err
		}
	}

	return result, totalReqs, firstErr
}

func (p *Provider) fetchChunk(
	ctx context.Context,
	region, namespace, metricName, stat string,
	period int64,
	startTime, endTime time.Time,
	chunkKeys []string,
	allItems map[string]map[string]string,
) (map[string]types.PointValue, int, error) {
	form := url.Values{
		"Action":    {"GetMetricData"},
		"Version":   {"2010-08-01"},
		"StartTime": {startTime.UTC().Format(time.RFC3339)},
		"EndTime":   {endTime.UTC().Format(time.RFC3339)},
	}

	idToKey := make(map[string]string, len(chunkKeys))
	qIndex := 0
	for _, k := range chunkKeys {
		dims := types.ToSlice(allItems[k])
		if len(dims) == 0 {
			continue
		}
		qIndex++
		qid := fmt.Sprintf("m%d", qIndex)
		idToKey[qid] = k
		prefix := fmt.Sprintf("MetricDataQueries.member.%d", qIndex)
		form.Set(prefix+".Id", qid)
		form.Set(prefix+".ReturnData", "true")
		form.Set(prefix+".MetricStat.Period", strconv.FormatInt(period, 10))
		form.Set(prefix+".MetricStat.Stat", stat)
		form.Set(prefix+".MetricStat.Metric.Namespace", namespace)
		form.Set(prefix+".MetricStat.Metric.MetricName", metricName)
		for di, d := range dims {
			dPrefix := fmt.Sprintf("%s.MetricStat.Metric.Dimensions.member.%d", prefix, di+1)
			form.Set(dPrefix+".Name", d.Name)
			form.Set(dPrefix+".Value", d.Value)
		}
	}
	if qIndex == 0 {
		return nil, 0, nil
	}

	host := fmt.Sprintf("monitoring.%s.amazonaws.com", region)
	var resp struct {
		Result struct {
			MetricDataResults []struct {
				ID         string   `xml:"Id"`
				Timestamps []string `xml:"Timestamps>member"`
				Values     []string `xml:"Values>member"`
			} `xml:"MetricDataResults>member"`
		} `xml:"GetMetricDataResult"`
	}

	n, err := p.client.DoQuery(ctx, "monitoring", region, host, "GetMetricData", form, &resp)
	if err != nil {
		return nil, n, err
	}

	out := make(map[string]types.PointValue, len(resp.Result.MetricDataResults))
	for _, item := range resp.Result.MetricDataResults {
		key, ok := idToKey[item.ID]
		if !ok {
			continue
		}
		if pv, ok := latestCloudWatchPoint(item.Timestamps, item.Values); ok {
			out[key] = pv
		}
	}
	return out, n, nil
}

func latestCloudWatchPoint(timestamps, values []string) (types.PointValue, bool) {
	n := len(timestamps)
	if len(values) < n {
		n = len(values)
	}
	found := false
	var latestTS time.Time
	var latestVal float64

	for i := 0; i < n; i++ {
		val, err := strconv.ParseFloat(strings.TrimSpace(values[i]), 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			continue
		}
		ts := parseISO8601(timestamps[i])
		if !found || !ts.Before(latestTS) {
			found = true
			latestTS = ts
			latestVal = val
		}
	}
	if !found {
		return types.PointValue{}, false
	}
	return types.PointValue{Timestamp: latestTS, Value: latestVal}, true
}

func cloneTargets(in []types.ServiceTarget) []types.ServiceTarget {
	out := make([]types.ServiceTarget, len(in))
	for i, t := range in {
		dims := make(map[string]string, len(t.Dimensions))
		for k, v := range t.Dimensions {
			dims[k] = v
		}
		extra := make(map[string]string, len(t.ExtraLabels))
		for k, v := range t.ExtraLabels {
			extra[k] = v
		}
		t.Dimensions = dims
		t.ExtraLabels = extra
		out[i] = t
	}
	return out
}

func compactMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		if strings.TrimSpace(v) != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}
