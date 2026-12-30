package catalog

import (
	"fmt"
	"strings"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

// ServiceSpec defines a cloud service's default namespace, statistical defaults,
// optional fixed regions (for global services like CloudFront or Global Accelerator),
// and complete cloud-metric -> output-suffix mapping.
type ServiceSpec struct {
	Cloud            string
	Service          string
	DefaultNamespace string
	DefaultPeriod    int64         // Optional override in seconds (e.g. 300 for CloudFront)
	DefaultWindow    time.Duration // Optional lookback window override (e.g. 15m for CloudFront)
	FixedRegions     []string      // Optional fixed regions for global services
	Metrics          []types.MetricSpec
	bySource         map[string]types.MetricSpec
}

// Lookup finds a MetricSpec by its cloud provider MetricName.
func (s *ServiceSpec) Lookup(sourceName string) (types.MetricSpec, bool) {
	m, ok := s.bySource[sourceName]
	return m, ok
}

// SelectMetrics filters the service catalog by whitelist. An empty whitelist
// selects every built-in metric in the catalog plus any custom_metrics overrides.
func (s *ServiceSpec) SelectMetrics(whitelist []string, custom map[string]string, fallbackSuffix func(string) string) []types.MetricSpec {
	if len(whitelist) == 0 {
		out := make([]types.MetricSpec, 0, len(s.Metrics)+len(custom))
		seen := make(map[string]struct{}, len(s.Metrics))
		for _, m := range s.Metrics {
			if override, ok := custom[m.SourceName]; ok && strings.TrimSpace(override) != "" {
				m.Suffix = strings.TrimSpace(override)
			}
			out = append(out, m)
			seen[m.SourceName] = struct{}{}
		}
		for src, suf := range custom {
			if _, ok := seen[src]; ok {
				continue
			}
			if strings.TrimSpace(src) == "" || strings.TrimSpace(suf) == "" {
				continue
			}
			out = append(out, types.MetricSpec{
				SourceName: strings.TrimSpace(src),
				Suffix:     strings.TrimSpace(suf),
			})
		}
		return out
	}

	out := make([]types.MetricSpec, 0, len(whitelist))
	seen := make(map[string]struct{}, len(whitelist))
	for _, raw := range whitelist {
		src := strings.TrimSpace(raw)
		if src == "" {
			continue
		}
		if _, dup := seen[src]; dup {
			continue
		}
		seen[src] = struct{}{}

		if m, ok := s.bySource[src]; ok {
			if suf, hasOverride := custom[src]; hasOverride && strings.TrimSpace(suf) != "" {
				m.Suffix = strings.TrimSpace(suf)
			}
			out = append(out, m)
			continue
		}
		if suf, ok := custom[src]; ok && strings.TrimSpace(suf) != "" {
			out = append(out, types.MetricSpec{SourceName: src, Suffix: strings.TrimSpace(suf)})
			continue
		}
		if fallbackSuffix != nil {
			out = append(out, types.MetricSpec{SourceName: src, Suffix: fallbackSuffix(src)})
		}
	}
	return out
}

var registry = map[string]*ServiceSpec{}

func register(spec *ServiceSpec) {
	spec.Cloud = strings.ToLower(strings.TrimSpace(spec.Cloud))
	spec.Service = strings.ToLower(strings.TrimSpace(spec.Service))
	spec.bySource = make(map[string]types.MetricSpec, len(spec.Metrics))
	for _, m := range spec.Metrics {
		spec.bySource[m.SourceName] = m
	}
	registry[spec.Cloud+"/"+spec.Service] = spec
}

// Get returns the built-in ServiceSpec for a (cloud, service) pair.
func Get(cloud, service string) (*ServiceSpec, error) {
	key := strings.ToLower(strings.TrimSpace(cloud)) + "/" + strings.ToLower(strings.TrimSpace(service))
	spec, ok := registry[key]
	if !ok {
		return nil, fmt.Errorf("catalog: unsupported cloud/service %q", key)
	}
	return spec, nil
}

// SupportedServices returns all built-in services for a given cloud provider.
func SupportedServices(cloud string) []string {
	switch strings.ToLower(strings.TrimSpace(cloud)) {
	case "tencent":
		return []string{"cvm", "cdb", "redis", "clb", "ckafka"}
	case "aliyun":
		return []string{"ecs", "rds", "redis", "kafka", "clickhouse", "slb"}
	case "aws":
		return []string{"ec2", "rds", "elasticache", "msk", "elb", "cloudfront", "lambda", "globalaccelerator"}
	default:
		return nil
	}
}
