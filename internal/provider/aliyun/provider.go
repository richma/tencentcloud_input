package aliyun

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	defaultBatchSize = 50
	defaultCacheTTL  = 15 * time.Minute
	cmsDomainPublic  = "metrics.cn-hangzhou.aliyuncs.com"
	cmsVersion       = "2019-01-01"
)

// Config configures the Alibaba Cloud provider driver.
type Config struct {
	AccessKeyID         string
	AccessKeySecret     string
	SecurityToken       string
	UseInstanceRole     bool
	RoleName            string
	UseInternalEndpoint bool
	Endpoint            string
	CustomEndpoints     map[string]string
	Timeout             time.Duration
	RateLimit           int
	MaxRetries          int
	DiscoveryCacheTTL   time.Duration
}

type cachedTargets struct {
	targets []types.ServiceTarget
	builtAt time.Time
}

// Provider implements provider.Provider for Alibaba Cloud (DescribeMetricLast + RPC HMAC-SHA1).
type Provider struct {
	client              *Client
	useInternalEndpoint bool
	cmsEndpoint         string
	cacheTTL            time.Duration

	mu    sync.RWMutex
	cache map[string]*cachedTargets
}

// New creates an Alibaba Cloud provider driver.
func New(cfg Config) (*Provider, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	var credProvider CredentialProvider
	if cfg.UseInstanceRole {
		credProvider = NewECSRoleCredentialProvider(cfg.RoleName, &http.Client{Timeout: timeout})
	} else {
		credProvider = StaticCredentialProvider{
			Creds: Credentials{
				AccessKeyID:     cfg.AccessKeyID,
				AccessKeySecret: cfg.AccessKeySecret,
				SecurityToken:   cfg.SecurityToken,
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
		client:              client,
		useInternalEndpoint: cfg.UseInternalEndpoint,
		cmsEndpoint:         strings.TrimSpace(cfg.Endpoint),
		cacheTTL:            ttl,
		cache:               make(map[string]*cachedTargets),
	}, nil
}

func (p *Provider) Cloud() string         { return "aliyun" }
func (p *Provider) DefaultBatchSize() int { return defaultBatchSize }
func (p *Provider) Close()                { p.client.Close() }

// Discover resolves live Alibaba Cloud instances for ecs/rds/redis/kafka/clickhouse/slb.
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

func (p *Provider) fetchService(ctx context.Context, svc, region string) ([]types.ServiceTarget, int, error) {
	switch svc {
	case "ecs":
		return p.discoverECS(ctx, region)
	case "rds":
		return p.discoverRDS(ctx, region)
	case "redis":
		return p.discoverRedis(ctx, region)
	case "kafka":
		return p.discoverKafka(ctx, region)
	case "clickhouse":
		return p.discoverClickHouse(ctx, region)
	case "slb":
		return p.discoverSLB(ctx, region)
	default:
		return nil, 0, fmt.Errorf("aliyun: unsupported service %q for auto-discovery", svc)
	}
}

func (p *Provider) discoverECS(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var out []types.ServiceTarget
	reqs := 0
	for page := 1; ; page++ {
		var resp struct {
			TotalCount int `json:"TotalCount"`
			Instances  struct {
				Instance []struct {
					InstanceID   string `json:"InstanceId"`
					InstanceName string `json:"InstanceName"`
					ZoneID       string `json:"ZoneId"`
					Status       string `json:"Status"`
				} `json:"Instance"`
			} `json:"Instances"`
		}
		n, err := p.client.Call(ctx, "ecs", "ecs.aliyuncs.com", "2014-05-26", "DescribeInstances", map[string]string{
			"RegionId":   region,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "100",
		}, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		items := resp.Instances.Instance
		for _, ins := range items {
			if ins.InstanceID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.InstanceID,
				InstanceName: nonEmpty(ins.InstanceName, ins.InstanceID),
				Namespace:    "acs_ecs_dashboard",
				Dimensions:   map[string]string{"instanceId": ins.InstanceID},
				ExtraLabels:  compactMap(map[string]string{"zone": ins.ZoneID}),
			})
		}
		if len(items) < 100 || (resp.TotalCount > 0 && len(out) >= resp.TotalCount) {
			break
		}
	}
	return out, reqs, nil
}

func (p *Provider) discoverRDS(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var out []types.ServiceTarget
	reqs := 0
	for page := 1; ; page++ {
		var resp struct {
			TotalRecordCount int `json:"TotalRecordCount"`
			Items            struct {
				DBInstance []struct {
					DBInstanceID          string `json:"DBInstanceId"`
					DBInstanceDescription string `json:"DBInstanceDescription"`
					ZoneID                string `json:"ZoneId"`
					EngineVersion         string `json:"EngineVersion"`
				} `json:"DBInstance"`
			} `json:"Items"`
		}
		n, err := p.client.Call(ctx, "rds", "rds.aliyuncs.com", "2014-08-15", "DescribeDBInstances", map[string]string{
			"RegionId":   region,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "100",
		}, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		items := resp.Items.DBInstance
		for _, ins := range items {
			if ins.DBInstanceID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.DBInstanceID,
				InstanceName: nonEmpty(ins.DBInstanceDescription, ins.DBInstanceID),
				Namespace:    "acs_rds_dashboard",
				Dimensions:   map[string]string{"instanceId": ins.DBInstanceID},
				ExtraLabels:  compactMap(map[string]string{"zone": ins.ZoneID, "engine_version": ins.EngineVersion}),
			})
		}
		if len(items) < 100 || (resp.TotalRecordCount > 0 && len(out) >= resp.TotalRecordCount) {
			break
		}
	}
	return out, reqs, nil
}

func (p *Provider) discoverRedis(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var out []types.ServiceTarget
	reqs := 0
	for page := 1; ; page++ {
		var resp struct {
			TotalCount int `json:"TotalCount"`
			Instances  struct {
				KVStoreInstance []struct {
					InstanceID   string `json:"InstanceId"`
					InstanceName string `json:"InstanceName"`
					ZoneID       string `json:"ZoneId"`
				} `json:"KVStoreInstance"`
			} `json:"Instances"`
		}
		n, err := p.client.Call(ctx, "redis", "r-kvstore.aliyuncs.com", "2015-01-01", "DescribeInstances", map[string]string{
			"RegionId":   region,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "50",
		}, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		items := resp.Instances.KVStoreInstance
		for _, ins := range items {
			if ins.InstanceID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.InstanceID,
				InstanceName: nonEmpty(ins.InstanceName, ins.InstanceID),
				Namespace:    "acs_kvstore",
				Dimensions:   map[string]string{"instanceId": ins.InstanceID},
				ExtraLabels:  compactMap(map[string]string{"zone": ins.ZoneID}),
			})
		}
		if len(items) < 50 || (resp.TotalCount > 0 && len(out) >= resp.TotalCount) {
			break
		}
	}
	return out, reqs, nil
}

func (p *Provider) discoverKafka(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var rawResp struct {
		InstanceList json.RawMessage `json:"InstanceList"`
	}
	domain := fmt.Sprintf("alikafka.%s.aliyuncs.com", region)
	n, err := p.client.Call(ctx, "kafka", domain, "2019-09-16", "GetInstanceList", map[string]string{
		"RegionId": region,
	}, &rawResp)
	if err != nil {
		return nil, n, err
	}

	type kafkaItem struct {
		InstanceID   string `json:"InstanceId"`
		Name         string `json:"Name"`
		InstanceName string `json:"InstanceName"`
	}
	var items []kafkaItem
	var wrapped struct {
		InstanceVO []kafkaItem `json:"InstanceVO"`
	}
	if err := json.Unmarshal(rawResp.InstanceList, &wrapped); err == nil && len(wrapped.InstanceVO) > 0 {
		items = wrapped.InstanceVO
	} else {
		_ = json.Unmarshal(rawResp.InstanceList, &items)
	}

	out := make([]types.ServiceTarget, 0, len(items))
	for _, ins := range items {
		if ins.InstanceID == "" {
			continue
		}
		name := nonEmpty(ins.Name, nonEmpty(ins.InstanceName, ins.InstanceID))
		out = append(out, types.ServiceTarget{
			Region:       region,
			InstanceID:   ins.InstanceID,
			InstanceName: name,
			Namespace:    "acs_kafka",
			Dimensions:   map[string]string{"instanceId": ins.InstanceID},
		})
	}
	return out, n, nil
}

func (p *Provider) discoverClickHouse(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var out []types.ServiceTarget
	reqs := 0
	domain := fmt.Sprintf("clickhouse.%s.aliyuncs.com", region)
	for page := 1; ; page++ {
		var resp struct {
			TotalCount int `json:"TotalCount"`
			DBClusters struct {
				DBCluster []struct {
					DBClusterID          string `json:"DBClusterId"`
					DBClusterDescription string `json:"DBClusterDescription"`
					ZoneID               string `json:"ZoneId"`
				} `json:"DBCluster"`
			} `json:"DBClusters"`
		}
		n, err := p.client.Call(ctx, "clickhouse", domain, "2019-11-11", "DescribeDBClusters", map[string]string{
			"RegionId":   region,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "100",
		}, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		items := resp.DBClusters.DBCluster
		for _, ins := range items {
			if ins.DBClusterID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.DBClusterID,
				InstanceName: nonEmpty(ins.DBClusterDescription, ins.DBClusterID),
				Namespace:    "acs_clickhouse",
				Dimensions:   map[string]string{"logic_name": ins.DBClusterID},
				ExtraLabels:  compactMap(map[string]string{"zone": ins.ZoneID}),
			})
		}
		if len(items) < 100 || (resp.TotalCount > 0 && len(out) >= resp.TotalCount) {
			break
		}
	}
	return out, reqs, nil
}

func (p *Provider) discoverSLB(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	var out []types.ServiceTarget
	reqs := 0
	for page := 1; ; page++ {
		var resp struct {
			TotalCount    int `json:"TotalCount"`
			LoadBalancers struct {
				LoadBalancer []struct {
					LoadBalancerID   string `json:"LoadBalancerId"`
					LoadBalancerName string `json:"LoadBalancerName"`
					Address          string `json:"Address"`
				} `json:"LoadBalancer"`
			} `json:"LoadBalancers"`
		}
		n, err := p.client.Call(ctx, "slb", "slb.aliyuncs.com", "2014-05-15", "DescribeLoadBalancers", map[string]string{
			"RegionId":   region,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "50",
		}, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		items := resp.LoadBalancers.LoadBalancer
		for _, ins := range items {
			if ins.LoadBalancerID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.LoadBalancerID,
				InstanceName: nonEmpty(ins.LoadBalancerName, ins.LoadBalancerID),
				Namespace:    "acs_slb_dashboard",
				Dimensions:   map[string]string{"instanceId": ins.LoadBalancerID},
				ExtraLabels:  compactMap(map[string]string{"vip": ins.Address}),
			})
		}
		if len(items) < 50 || (resp.TotalCount > 0 && len(out) >= resp.TotalCount) {
			break
		}
	}
	return out, reqs, nil
}

// FetchBatch queries Alibaba Cloud Monitor DescribeMetricLast in batches of up to 50 instances.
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
		chunkRes, n, err := p.fetchChunk(ctx, q.Region, q.Namespace, q.MetricName, period, chunkKeys, q.Items)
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
				sRes, sn, serr := p.fetchChunk(ctx, q.Region, q.Namespace, q.MetricName, period, []string{sk}, q.Items)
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
	region, namespace, metricName string,
	period int64,
	chunkKeys []string,
	allItems map[string]map[string]string,
) (map[string]types.PointValue, int, error) {
	dimObjects := make([]map[string]string, 0, len(chunkKeys))
	activeKeys := make([]string, 0, len(chunkKeys))
	for _, k := range chunkKeys {
		if d := allItems[k]; len(d) > 0 {
			dimObjects = append(dimObjects, d)
			activeKeys = append(activeKeys, k)
		}
	}
	if len(dimObjects) == 0 {
		return nil, 0, nil
	}
	dimsJSON, err := json.Marshal(dimObjects)
	if err != nil {
		return nil, 0, err
	}

	domain := p.cmsEndpoint
	if domain == "" {
		if p.useInternalEndpoint && region != "" {
			domain = fmt.Sprintf("metrics-vpc.%s.aliyuncs.com", region)
		} else {
			domain = cmsDomainPublic
		}
	}

	var resp struct {
		Datapoints json.RawMessage `json:"Datapoints"`
	}
	n, err := p.client.Call(ctx, "cms", domain, cmsVersion, "DescribeMetricLast", map[string]string{
		"Namespace":  namespace,
		"MetricName": metricName,
		"Dimensions": string(dimsJSON),
		"Period":     strconv.FormatInt(period, 10),
	}, &resp)
	if err != nil {
		return nil, n, err
	}

	var points []map[string]any
	if len(resp.Datapoints) > 0 {
		var asString string
		if err := json.Unmarshal(resp.Datapoints, &asString); err == nil {
			if strings.TrimSpace(asString) != "" {
				_ = json.Unmarshal([]byte(asString), &points)
			}
		} else {
			_ = json.Unmarshal(resp.Datapoints, &points)
		}
	}

	type latestEntry struct {
		ts    int64
		value float64
	}
	latest := make(map[string]latestEntry, len(activeKeys))
	for _, pt := range points {
		matchedKey := matchPointDims(pt, activeKeys, allItems)
		if matchedKey == "" {
			continue
		}
		val, ok := extractAliyunValue(pt)
		if !ok {
			continue
		}
		ts := extractTimestampMillis(pt["timestamp"])
		prev, exists := latest[matchedKey]
		if !exists || ts >= prev.ts {
			latest[matchedKey] = latestEntry{ts: ts, value: val}
		}
	}

	out := make(map[string]types.PointValue, len(latest))
	for k, e := range latest {
		var t time.Time
		if e.ts > 0 {
			t = time.UnixMilli(e.ts)
		}
		out[k] = types.PointValue{Timestamp: t, Value: e.value}
	}
	return out, n, nil
}

func matchPointDims(pt map[string]any, order []string, allItems map[string]map[string]string) string {
	for _, key := range order {
		dims := allItems[key]
		matched := true
		for dk, dv := range dims {
			if fmt.Sprint(pt[dk]) != dv {
				matched = false
				break
			}
		}
		if matched {
			return key
		}
	}
	return ""
}

func extractAliyunValue(pt map[string]any) (float64, bool) {
	for _, field := range []string{"Average", "Value", "Maximum", "Sum"} {
		raw, ok := pt[field]
		if !ok || raw == nil {
			continue
		}
		if f, ok := toFloat(raw); ok {
			return f, true
		}
	}
	return 0, false
}

func toFloat(v any) (float64, bool) {
	switch val := v.(type) {
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return 0, false
		}
		return val, true
	case int64:
		return float64(val), true
	case string:
		if strings.TrimSpace(val) == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func extractTimestampMillis(v any) int64 {
	if f, ok := toFloat(v); ok {
		return int64(f)
	}
	return 0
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
