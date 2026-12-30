package types

import (
	"sort"
	"strings"
	"time"
)

// Dimension represents a single cloud monitoring dimension key-value pair.
type Dimension struct {
	Name  string `json:"Name" toml:"name"`
	Value string `json:"Value" toml:"value"`
}

// ServiceTarget represents one monitorable cloud resource instance across
// Tencent Cloud, Alibaba Cloud, and AWS.
type ServiceTarget struct {
	Region       string
	InstanceID   string
	InstanceName string
	Namespace    string
	Dimensions   map[string]string
	ExtraLabels  map[string]string
}

// DimsKey returns a deterministic canonical key for a dimension map.
func DimsKey(dims map[string]string) string {
	if len(dims) == 0 {
		return ""
	}
	keys := make([]string, 0, len(dims))
	for k := range dims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(dims[k])
	}
	return b.String()
}

// ToSlice converts a dimension map into a deterministic sorted slice.
func ToSlice(dims map[string]string) []Dimension {
	if len(dims) == 0 {
		return nil
	}
	keys := make([]string, 0, len(dims))
	for k := range dims {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Dimension, 0, len(keys))
	for _, k := range keys {
		out = append(out, Dimension{Name: k, Value: dims[k]})
	}
	return out
}

// MetricSpec maps one cloud provider MetricName to its Prometheus output suffix,
// description, statistical aggregation (used by AWS CloudWatch), and optional
// exact dimension key filter (used when a single service mixes resource levels,
// such as AWS ELB LoadBalancer vs TargetGroup or Global Accelerator Listener vs EndpointGroup).
type MetricSpec struct {
	SourceName   string
	Suffix       string
	Description  string
	Stat         string   // Optional: Average / Sum / Maximum (AWS CloudWatch)
	RequiredDims []string // Optional exact dimension key set filter
}

// SupportsDims reports whether this metric applies to an instance with dims.
func (m MetricSpec) SupportsDims(dims map[string]string) bool {
	if len(m.RequiredDims) == 0 {
		return true
	}
	if len(dims) != len(m.RequiredDims) {
		return false
	}
	for _, k := range m.RequiredDims {
		if _, ok := dims[k]; !ok {
			return false
		}
	}
	return true
}

// PointValue holds the newest valid value and its cloud-side timestamp for a target.
type PointValue struct {
	Timestamp time.Time
	Value     float64
}

// Sample represents one normalized metric sample emitted by the collector engine.
type Sample struct {
	Name      string
	Value     float64
	Timestamp time.Time
	Labels    map[string]string
}
