package provider

import (
	"context"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

// BatchQueryParams defines a single cloud-monitor batch query across one
// (region, namespace, metric) tuple for multiple resource targets.
type BatchQueryParams struct {
	Region         string
	Namespace      string
	MetricName     string
	Stat           string // Average / Sum / Maximum (used by AWS CloudWatch)
	Period         int64  // statistical granularity in seconds
	StartTime      time.Time
	EndTime        time.Time
	Items          map[string]map[string]string // dimsKey -> dimensions map
	Order          []string                     // deterministic key order
	BatchSize      int
	FallbackSingle bool
}

// Provider abstracts cloud-vendor differences behind a single native Go interface:
//   - Tencent Cloud: GetMonitorData + TC3-HMAC-SHA256
//   - Alibaba Cloud: DescribeMetricLast + RPC HMAC-SHA1
//   - AWS:           CloudWatch GetMetricData + SigV4
type Provider interface {
	Cloud() string
	DefaultBatchSize() int
	Discover(ctx context.Context, service, region string) ([]types.ServiceTarget, int, error)
	FetchBatch(ctx context.Context, p BatchQueryParams) (map[string]types.PointValue, int, error)
	Close()
}
