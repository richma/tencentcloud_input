package monitor

import (
	"context"
	"math"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/tc3"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	monitorService = "monitor"
	monitorVersion = "2018-07-24"

	// DefaultBatchSize is the max instances per GetMonitorData batch call.
	DefaultBatchSize = 50
	// DefaultPeriod is the standard 60-second Tencent Cloud Monitor granularity.
	DefaultPeriod = int64(60)
	// DefaultQueryWindow is the default lookback window (5 minutes).
	DefaultQueryWindow = 5 * time.Minute
)

var cstLocation = time.FixedZone("CST", 8*3600)

// Client wraps Tencent Cloud Monitor GetMonitorData with batch prefetch,
// dimension matching (plus positional fallback), and single-target fallback.
type Client struct {
	tc *tc3.Client
}

// New creates a Cloud Monitor API client.
func New(tc *tc3.Client) *Client {
	return &Client{tc: tc}
}

type getMonitorDataReq struct {
	Namespace  string                  `json:"Namespace"`
	MetricName string                  `json:"MetricName"`
	Period     int64                   `json:"Period"`
	StartTime  string                  `json:"StartTime"`
	EndTime    string                  `json:"EndTime"`
	Instances  []getMonitorDataInstReq `json:"Instances"`
}

type getMonitorDataInstReq struct {
	Dimensions []types.Dimension `json:"Dimensions"`
}

type getMonitorDataResp struct {
	Period     int64  `json:"Period"`
	MetricName string `json:"MetricName"`
	DataPoints []struct {
		Dimensions []types.Dimension `json:"Dimensions"`
		Timestamps []int64           `json:"Timestamps"`
		Values     []*float64        `json:"Values"`
	} `json:"DataPoints"`
}

// BatchQueryParams controls a batched GetMonitorData fetch for one (region, namespace, metric).
type BatchQueryParams struct {
	Region         string
	Namespace      string
	MetricName     string
	Period         int64
	StartTime      time.Time
	EndTime        time.Time
	Items          map[string]map[string]string // dimsKey -> dimensions map
	Order          []string                     // deterministic key order matching Items
	BatchSize      int
	FallbackSingle bool // fall back to single-target calls if a batch request fails
}

// FetchBatch queries one metric across all targets in chunks of BatchSize and returns
// map[dimsKey]PointValue (latest non-null finite point per target) plus total API attempts.
func (c *Client) FetchBatch(ctx context.Context, p BatchQueryParams) (map[string]types.PointValue, int, error) {
	if len(p.Items) == 0 {
		return nil, 0, nil
	}
	batchSize := p.BatchSize
	if batchSize <= 0 || batchSize > DefaultBatchSize {
		batchSize = DefaultBatchSize
	}
	period := p.Period
	if period <= 0 {
		period = DefaultPeriod
	}

	keys := p.Order
	if len(keys) == 0 {
		keys = make([]string, 0, len(p.Items))
		for k := range p.Items {
			keys = append(keys, k)
		}
	}

	startStr := formatCST(p.StartTime)
	endStr := formatCST(p.EndTime)

	result := make(map[string]types.PointValue, len(keys))
	totalReqs := 0
	var firstErr error

	for i := 0; i < len(keys); i += batchSize {
		end := i + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		chunkKeys := keys[i:end]
		chunkResult, n, err := c.fetchChunk(ctx, p.Region, p.Namespace, p.MetricName, period, startStr, endStr, chunkKeys, p.Items)
		totalReqs += n
		if err == nil {
			for k, v := range chunkResult {
				result[k] = v
			}
			continue
		}

		// Do not fall back on context cancellation or credential errors.
		if ctx.Err() != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if apiErr, ok := err.(*tc3.APIError); ok && apiErr.IsUnauthorized() {
			if firstErr == nil {
				firstErr = err
			}
			break
		}

		// Resilience fallback: when a batch fails (e.g. one
		// instance has incompatible spec/dimensions), fall back to per-instance queries
		// so the remaining healthy instances still report metrics.
		if p.FallbackSingle && len(chunkKeys) > 1 {
			for _, singleKey := range chunkKeys {
				singleRes, sn, serr := c.fetchChunk(ctx, p.Region, p.Namespace, p.MetricName, period, startStr, endStr, []string{singleKey}, p.Items)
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
				for k, v := range singleRes {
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

func (c *Client) fetchChunk(
	ctx context.Context,
	region, namespace, metricName string,
	period int64,
	startStr, endStr string,
	chunkKeys []string,
	allItems map[string]map[string]string,
) (map[string]types.PointValue, int, error) {
	instReqs := make([]getMonitorDataInstReq, 0, len(chunkKeys))
	activeKeys := make([]string, 0, len(chunkKeys))
	chunkMap := make(map[string]map[string]string, len(chunkKeys))

	for _, k := range chunkKeys {
		dims := allItems[k]
		if len(dims) == 0 {
			continue
		}
		instReqs = append(instReqs, getMonitorDataInstReq{Dimensions: types.ToSlice(dims)})
		activeKeys = append(activeKeys, k)
		chunkMap[k] = dims
	}
	if len(instReqs) == 0 {
		return nil, 0, nil
	}

	var resp getMonitorDataResp
	n, err := c.tc.CallWithRegion(ctx, monitorService, monitorVersion, "GetMonitorData", region, getMonitorDataReq{
		Namespace:  namespace,
		MetricName: metricName,
		Period:     period,
		StartTime:  startStr,
		EndTime:    endStr,
		Instances:  instReqs,
	}, &resp)
	if err != nil {
		return nil, n, err
	}

	out := make(map[string]types.PointValue, len(resp.DataPoints))
	for idx, dp := range resp.DataPoints {
		var key string
		if len(dp.Dimensions) > 0 {
			found := make(map[string]string, len(dp.Dimensions))
			for _, d := range dp.Dimensions {
				found[d.Name] = d.Value
			}
			key = matchDims(found, activeKeys, chunkMap)
		} else if idx < len(activeKeys) {
			// Match by response index when Tencent Cloud omits Dimensions in DataPoints
			// (mirrors lib/cloudmonitor.py:206-207).
			key = activeKeys[idx]
		}
		if key == "" {
			continue
		}
		if pv, ok := latestValidPoint(dp.Timestamps, dp.Values); ok {
			out[key] = pv
		}
	}
	return out, n, nil
}

func matchDims(found map[string]string, order []string, items map[string]map[string]string) string {
	for _, key := range order {
		dims := items[key]
		matched := true
		for dk, dv := range dims {
			if found[dk] != dv {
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

func latestValidPoint(timestamps []int64, values []*float64) (types.PointValue, bool) {
	n := len(timestamps)
	if len(values) < n {
		n = len(values)
	}
	latestIdx := -1
	var latestTS int64
	for i := 0; i < n; i++ {
		v := values[i]
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		if latestIdx == -1 || timestamps[i] >= latestTS {
			latestIdx = i
			latestTS = timestamps[i]
		}
	}
	if latestIdx < 0 {
		return types.PointValue{}, false
	}
	return types.PointValue{
		Timestamp: time.Unix(latestTS, 0),
		Value:     *values[latestIdx],
	}, true
}

func formatCST(t time.Time) string {
	return t.In(cstLocation).Format("2006-01-02T15:04:05+08:00")
}
