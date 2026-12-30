package collector

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/catalog"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/naming"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	DefaultMetricPrefix = "cloud"
	DefaultPeriod       = 60 * time.Second
	DefaultQueryWindow  = 5 * time.Minute
	DefaultConcurrency  = 5
)

// ServicePlan describes one cloud service collection unit inside an account engine.
type ServicePlan struct {
	Service       string
	Regions       []string
	Namespace     string
	Metrics       []string
	CustomMetrics map[string]string
	Targets       []types.ServiceTarget
	Period        int64
	QueryWindow   time.Duration

	spec            *catalog.ServiceSpec
	resolvedMetrics []types.MetricSpec
}

// EngineConfig configures a multi-region, multi-service collection engine for one cloud account.
type EngineConfig struct {
	Cloud             string
	Account           string
	Regions           []string
	Services          []*ServicePlan
	Provider          provider.Provider
	BaseLabels        map[string]string
	MetricPrefix      string // default "cloud" -> cloud_<cloud>_<service>_<suffix>
	Period            time.Duration
	QueryWindow       time.Duration
	Delay             time.Duration
	Concurrency       int
	BatchSize         int
	FallbackSingle    bool
	EnrichExtraLabels bool
	UseCloudTimestamp bool
}

// Engine orchestrates resource discovery, batched cloud-monitor fetching, and
// Prometheus-compatible sample generation for a single cloud account.
type Engine struct {
	cfg EngineConfig
}

// NewEngine validates ServicePlans against the catalog and returns a ready Engine.
func NewEngine(cfg EngineConfig) (*Engine, error) {
	cfg.Cloud = strings.ToLower(strings.TrimSpace(cfg.Cloud))
	if cfg.Cloud == "" {
		cfg.Cloud = "tencent"
	}
	if cfg.Provider == nil {
		return nil, fmt.Errorf("collector: provider is required")
	}
	if strings.TrimSpace(cfg.Account) == "" {
		cfg.Account = "default"
	}
	if strings.TrimSpace(cfg.MetricPrefix) == "" {
		cfg.MetricPrefix = DefaultMetricPrefix
	}
	if cfg.Period <= 0 {
		cfg.Period = DefaultPeriod
	}
	if cfg.QueryWindow <= 0 {
		cfg.QueryWindow = DefaultQueryWindow
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = DefaultConcurrency
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = cfg.Provider.DefaultBatchSize()
	}
	if len(cfg.Services) == 0 {
		return nil, fmt.Errorf("collector: at least one service is required for %s/%s", cfg.Cloud, cfg.Account)
	}

	for _, svc := range cfg.Services {
		if svc == nil {
			continue
		}
		svc.Service = strings.ToLower(strings.TrimSpace(svc.Service))
		if svc.Service == "" {
			return nil, fmt.Errorf("collector: service name cannot be empty")
		}
		spec, err := catalog.Get(cfg.Cloud, svc.Service)
		if err != nil {
			if strings.TrimSpace(svc.Namespace) == "" || len(svc.Targets) == 0 {
				return nil, fmt.Errorf("collector: %w (or configure namespace and static targets)", err)
			}
			spec = &catalog.ServiceSpec{
				Cloud:            cfg.Cloud,
				Service:          svc.Service,
				DefaultNamespace: strings.TrimSpace(svc.Namespace),
			}
		}
		svc.spec = spec
		svc.resolvedMetrics = spec.SelectMetrics(svc.Metrics, svc.CustomMetrics, naming.SnakeCase)
		if len(svc.resolvedMetrics) == 0 {
			return nil, fmt.Errorf("collector: %s/%s resolved to zero metrics", cfg.Cloud, svc.Service)
		}
	}

	return &Engine{cfg: cfg}, nil
}

// Close releases underlying provider connections and rate-limiter goroutines.
func (e *Engine) Close() {
	if e.cfg.Provider != nil {
		e.cfg.Provider.Close()
	}
}

// Collect runs one full scrape cycle across all configured services and regions,
// invoking emit for every collected sample (thread-safe).
func (e *Engine) Collect(ctx context.Context, now time.Time, emit func(types.Sample)) {
	if now.IsZero() {
		now = time.Now()
	}
	var (
		emitMu    sync.Mutex
		hadErrors atomic.Bool
	)
	safeEmit := func(s types.Sample) {
		emitMu.Lock()
		emit(s)
		emitMu.Unlock()
	}

	for _, svc := range e.cfg.Services {
		if svc == nil || ctx.Err() != nil {
			continue
		}
		regions := e.resolveRegions(svc)
		for _, region := range regions {
			if ctx.Err() != nil {
				break
			}
			if ok := e.collectServiceRegion(ctx, svc, region, now, safeEmit); !ok {
				hadErrors.Store(true)
			}
		}
	}

	healthVal := 1.0
	if hadErrors.Load() {
		healthVal = 0.0
	}
	doneAt := time.Now()
	selfLabels := e.selfLabels(nil)
	safeEmit(types.Sample{
		Name:      e.cfg.MetricPrefix + "_monitor_scrape_success",
		Value:     healthVal,
		Timestamp: doneAt,
		Labels:    selfLabels,
	})
	safeEmit(types.Sample{
		Name:      e.cfg.MetricPrefix + "_monitor_scrape_duration_seconds",
		Value:     doneAt.Sub(now).Seconds(),
		Timestamp: doneAt,
		Labels:    e.selfLabels(nil),
	})
}

func (e *Engine) resolveRegions(svc *ServicePlan) []string {
	if len(svc.Regions) > 0 {
		return svc.Regions
	}
	if len(svc.spec.FixedRegions) > 0 {
		return svc.spec.FixedRegions
	}
	return e.cfg.Regions
}

func (e *Engine) collectServiceRegion(
	ctx context.Context,
	svc *ServicePlan,
	region string,
	now time.Time,
	emit func(types.Sample),
) bool {
	targets, reqCount, err := e.resolveTargets(ctx, svc, region)
	if reqCount > 0 {
		e.emitAPICount(emit, region, svc.Service, "", "Discovery", reqCount, err == nil, now)
	}
	if err != nil {
		slog.Error("cloud resource discovery failed",
			"cloud", e.cfg.Cloud, "account", e.cfg.Account, "service", svc.Service, "region", region, "err", err)
		if len(targets) == 0 {
			return false
		}
	}

	emit(types.Sample{
		Name:      e.cfg.MetricPrefix + "_monitor_scrape_instances",
		Value:     float64(len(targets)),
		Timestamp: now,
		Labels: e.selfLabels(map[string]string{
			"region":  region,
			"service": svc.Service,
		}),
	})

	if len(targets) == 0 {
		return err == nil
	}

	type nsGroup struct {
		namespace string
		order     []string
		dimsByKey map[string]map[string]string
		byKey     map[string][]types.ServiceTarget
	}
	groups := make(map[string]*nsGroup)
	groupOrder := make([]string, 0, 2)

	for _, t := range targets {
		if len(t.Dimensions) == 0 {
			continue
		}
		ns := t.Namespace
		if ns == "" {
			ns = svc.spec.DefaultNamespace
		}
		g, ok := groups[ns]
		if !ok {
			g = &nsGroup{
				namespace: ns,
				dimsByKey: make(map[string]map[string]string),
				byKey:     make(map[string][]types.ServiceTarget),
			}
			groups[ns] = g
			groupOrder = append(groupOrder, ns)
		}
		dk := types.DimsKey(t.Dimensions)
		if _, exists := g.dimsByKey[dk]; !exists {
			g.order = append(g.order, dk)
			g.dimsByKey[dk] = t.Dimensions
		}
		g.byKey[dk] = append(g.byKey[dk], t)
	}

	period := svc.Period
	if period <= 0 {
		if svc.spec.DefaultPeriod > 0 {
			period = svc.spec.DefaultPeriod
		} else {
			period = int64(e.cfg.Period / time.Second)
		}
	}
	queryWindow := svc.QueryWindow
	if queryWindow <= 0 {
		if svc.spec.DefaultWindow > 0 {
			queryWindow = svc.spec.DefaultWindow
		} else {
			queryWindow = e.cfg.QueryWindow
		}
	}
	endTime := now.Add(-e.cfg.Delay)
	startTime := endTime.Add(-queryWindow)

	var (
		wg          sync.WaitGroup
		sem         = make(chan struct{}, e.cfg.Concurrency)
		regionError atomic.Bool
	)
	if err != nil {
		regionError.Store(true)
	}

	for _, ns := range groupOrder {
		g := groups[ns]
		for _, mSpec := range svc.resolvedMetrics {
			if ctx.Err() != nil {
				break
			}
			eligibleOrder := make([]string, 0, len(g.order))
			eligibleItems := make(map[string]map[string]string, len(g.order))
			for _, dk := range g.order {
				if mSpec.SupportsDims(g.dimsByKey[dk]) {
					eligibleOrder = append(eligibleOrder, dk)
					eligibleItems[dk] = g.dimsByKey[dk]
				}
			}
			if len(eligibleOrder) == 0 {
				continue
			}

			wg.Add(1)
			sem <- struct{}{}
			go func(group *nsGroup, spec types.MetricSpec, order []string, items map[string]map[string]string) {
				defer wg.Done()
				defer func() { <-sem }()

				values, n, qErr := e.cfg.Provider.FetchBatch(ctx, provider.BatchQueryParams{
					Region:         region,
					Namespace:      group.namespace,
					MetricName:     spec.SourceName,
					Stat:           spec.Stat,
					Period:         period,
					StartTime:      startTime,
					EndTime:        endTime,
					Items:          items,
					Order:          order,
					BatchSize:      e.cfg.BatchSize,
					FallbackSingle: e.cfg.FallbackSingle,
				})
				if n > 0 {
					e.emitAPICount(emit, region, svc.Service, spec.SourceName, "MonitorQuery", n, qErr == nil, now)
				}
				if qErr != nil {
					regionError.Store(true)
					slog.Warn("cloud monitor query failed",
						"cloud", e.cfg.Cloud,
						"account", e.cfg.Account,
						"service", svc.Service,
						"region", region,
						"namespace", group.namespace,
						"metric", spec.SourceName,
						"err", qErr,
					)
				}

				fullName := fmt.Sprintf("%s_%s_%s_%s", e.cfg.MetricPrefix, e.cfg.Cloud, svc.Service, spec.Suffix)
				for dk, pv := range values {
					for _, target := range group.byKey[dk] {
						ts := now
						if e.cfg.UseCloudTimestamp && !pv.Timestamp.IsZero() {
							ts = pv.Timestamp
						}
						emit(types.Sample{
							Name:      fullName,
							Value:     pv.Value,
							Timestamp: ts,
							Labels:    e.targetLabels(target),
						})
					}
				}
			}(g, mSpec, eligibleOrder, eligibleItems)
		}
	}
	wg.Wait()

	return !regionError.Load()
}

func (e *Engine) resolveTargets(ctx context.Context, svc *ServicePlan, region string) ([]types.ServiceTarget, int, error) {
	if len(svc.Targets) > 0 {
		out := make([]types.ServiceTarget, 0, len(svc.Targets))
		for _, t := range svc.Targets {
			if t.Region != "" && !strings.EqualFold(t.Region, region) {
				continue
			}
			copied := t
			if copied.Region == "" {
				copied.Region = region
			}
			if copied.Namespace == "" {
				copied.Namespace = svc.Namespace
			}
			if copied.Namespace == "" {
				copied.Namespace = svc.spec.DefaultNamespace
			}
			if copied.InstanceName == "" {
				copied.InstanceName = copied.InstanceID
			}
			out = append(out, copied)
		}
		return out, 0, nil
	}

	targets, reqs, err := e.cfg.Provider.Discover(ctx, svc.Service, region)
	if strings.TrimSpace(svc.Namespace) != "" {
		ns := strings.TrimSpace(svc.Namespace)
		for i := range targets {
			targets[i].Namespace = ns
		}
	}
	return targets, reqs, err
}

func (e *Engine) selfLabels(extra map[string]string) map[string]string {
	labels := make(map[string]string, len(e.cfg.BaseLabels)+len(extra)+2)
	maps.Copy(labels, e.cfg.BaseLabels)
	labels["cloud"] = e.cfg.Cloud
	labels["account"] = e.cfg.Account
	for k, v := range extra {
		if k != "" && v != "" {
			labels[k] = v
		}
	}
	return labels
}

func (e *Engine) targetLabels(target types.ServiceTarget) map[string]string {
	capHint := len(e.cfg.BaseLabels) + 5
	if e.cfg.EnrichExtraLabels {
		capHint += len(target.ExtraLabels)
	}
	labels := make(map[string]string, capHint)
	maps.Copy(labels, e.cfg.BaseLabels)
	labels["cloud"] = e.cfg.Cloud
	labels["account"] = e.cfg.Account
	labels["region"] = target.Region
	labels["instance_id"] = target.InstanceID
	labels["instance_name"] = target.InstanceName

	if e.cfg.EnrichExtraLabels {
		for k, v := range target.ExtraLabels {
			if k == "" || v == "" {
				continue
			}
			lk := naming.LabelKey(k)
			if _, exists := labels[lk]; !exists {
				labels[lk] = v
			}
		}
	}
	return labels
}

func (e *Engine) emitAPICount(emit func(types.Sample), region, service, metric, callee string, count int, ok bool, now time.Time) {
	status := "ok"
	if !ok {
		status = "error"
	}
	extra := map[string]string{
		"region":  region,
		"service": service,
		"callee":  callee,
		"status":  status,
	}
	if metric != "" {
		extra["metric_name"] = metric
	}
	emit(types.Sample{
		Name:      e.cfg.MetricPrefix + "_monitor_api_request_count",
		Value:     float64(count),
		Timestamp: now,
		Labels:    e.selfLabels(extra),
	})
}
