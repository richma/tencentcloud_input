package naming

import (
	"strings"
	"unicode"
)

// MetricName builds a Prometheus / Nightingale V9 friendly snake_case metric suffix
// from a Tencent Cloud namespace (e.g. "QCE/CDB") and metric name (e.g. "CpuUseRate").
//
// Example:
//   - ("QCE/CVM", "BaseCpuUsage")       -> "qce_cvm_base_cpu_usage"
//   - ("QCE/CDB", "CapacityRate")       -> "qce_cdb_capacity_rate"
//   - ("QCE/REDIS_MEM", "CmdHitsRatio") -> "qce_redis_mem_cmd_hits_ratio"
//   - ("QCE/LB_PUBLIC", "ClbHttp5xx")   -> "qce_lb_public_clb_http5xx"
//
// When passed to Categraf's types.NewSample("tencentcloud", suffix, ...), the final
// Prometheus metric name becomes "tencentcloud_<suffix>".
func MetricName(namespace, metric string) string {
	ns := SnakeCase(namespace)
	m := SnakeCase(metric)
	switch {
	case ns == "":
		return m
	case m == "":
		return ns
	default:
		return ns + "_" + m
	}
}

// LabelKey sanitizes an arbitrary Tencent Cloud dimension key into a valid
// Prometheus / Nightingale V9 label key in snake_case.
func LabelKey(key string) string {
	s := SnakeCase(key)
	if s == "" {
		return "unknown"
	}
	// Prometheus label names cannot start with a digit.
	if s[0] >= '0' && s[0] <= '9' {
		s = "l_" + s
	}
	return s
}

// SnakeCase converts PascalCase, camelCase, slash-separated, dot-separated, or
// hyphen-separated identifiers into clean lowercase snake_case without leading,
// trailing, or consecutive underscores.
func SnakeCase(input string) string {
	if input == "" {
		return ""
	}
	runes := []rune(strings.TrimSpace(input))
	var b strings.Builder
	b.Grow(len(runes) + 8)

	prevUnderscore := false
	writeUnderscore := func() {
		if b.Len() > 0 && !prevUnderscore {
			b.WriteByte('_')
			prevUnderscore = true
		}
	}

	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			writeUnderscore()
			continue
		}
		if unicode.IsUpper(r) {
			if i > 0 {
				prev := runes[i-1]
				nextIsLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
				if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextIsLower) {
					writeUnderscore()
				}
			}
			b.WriteRune(unicode.ToLower(r))
			prevUnderscore = false
			continue
		}
		b.WriteRune(r)
		prevUnderscore = false
	}

	return strings.Trim(b.String(), "_")
}
