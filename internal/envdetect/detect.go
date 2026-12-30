package envdetect

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	CloudUnknown = "unknown"
	CloudTencent = "tencent"
	CloudAliyun  = "aliyun"
	CloudAWS     = "aws"
)

// HostInfo describes the runtime cloud host environment discovered via
// instance metadata services (and DMI fallback).
type HostInfo struct {
	Cloud      string // "tencent", "aliyun", "aws", or "unknown"
	Region     string
	InstanceID string
	HasRole    bool
	RoleName   string
}

// Detector probes cloud metadata endpoints in parallel with a short timeout
// so startup never stalls on non-cloud or air-gapped hosts.
type Detector struct {
	client     *http.Client
	tencentURL string
	aliyunURL  string
	awsURL     string
	dmiPath    string
}

// NewDetector returns a Detector configured with official cloud metadata endpoints.
// Metadata probes explicitly bypass HTTP_PROXY so link-local endpoints always hit the host.
func NewDetector(timeout time.Duration) *Detector {
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	return &Detector{
		client: &http.Client{
			Timeout:   timeout,
			Transport: &http.Transport{Proxy: nil},
		},
		tencentURL: "http://metadata.tencentyun.com",
		aliyunURL:  "http://100.100.100.200",
		awsURL:     "http://169.254.169.254",
		dmiPath:    "/sys/class/dmi/id/sys_vendor",
	}
}

var (
	cachedOnce sync.Once
	cachedInfo HostInfo
)

// DetectCached runs host cloud detection once per process and caches the result.
func DetectCached(ctx context.Context) HostInfo {
	cachedOnce.Do(func() {
		cachedInfo = NewDetector(1200 * time.Millisecond).Detect(ctx)
	})
	return cachedInfo
}

// Detect concurrently probes Tencent Cloud, Alibaba Cloud, and AWS metadata
// services and falls back to Linux DMI sys_vendor if metadata is unreachable.
func (d *Detector) Detect(ctx context.Context) HostInfo {
	timeout := 1200 * time.Millisecond
	if d.client != nil && d.client.Timeout > 0 {
		timeout = d.client.Timeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	type probeResult struct {
		info HostInfo
		ok   bool
	}
	results := make(chan probeResult, 3)

	go func() {
		info, ok := d.probeTencent(probeCtx)
		results <- probeResult{info: info, ok: ok}
	}()
	go func() {
		info, ok := d.probeAliyun(probeCtx)
		results <- probeResult{info: info, ok: ok}
	}()
	go func() {
		info, ok := d.probeAWS(probeCtx)
		results <- probeResult{info: info, ok: ok}
	}()

	for i := 0; i < 3; i++ {
		res := <-results
		if res.ok {
			cancel()
			return res.info
		}
	}

	if cloud := d.detectFromDMI(); cloud != CloudUnknown {
		return HostInfo{Cloud: cloud}
	}
	return HostInfo{Cloud: CloudUnknown}
}

func (d *Detector) probeTencent(ctx context.Context) (HostInfo, bool) {
	if d.tencentURL == "" {
		return HostInfo{}, false
	}
	id, ok := d.getText(ctx, d.tencentURL+"/latest/meta-data/instance-id", nil)
	if !ok || id == "" {
		return HostInfo{}, false
	}
	region, _ := d.getText(ctx, d.tencentURL+"/latest/meta-data/placement/region", nil)
	roleRaw, roleOK := d.getText(ctx, d.tencentURL+"/latest/meta-data/cam/security-credentials/", nil)
	role := firstField(roleRaw)
	return HostInfo{
		Cloud:      CloudTencent,
		Region:     region,
		InstanceID: id,
		HasRole:    roleOK && role != "",
		RoleName:   role,
	}, true
}

func (d *Detector) probeAliyun(ctx context.Context) (HostInfo, bool) {
	if d.aliyunURL == "" {
		return HostInfo{}, false
	}
	id, ok := d.getText(ctx, d.aliyunURL+"/latest/meta-data/instance-id", nil)
	if !ok || id == "" {
		return HostInfo{}, false
	}
	region, _ := d.getText(ctx, d.aliyunURL+"/latest/meta-data/region-id", nil)
	roleRaw, roleOK := d.getText(ctx, d.aliyunURL+"/latest/meta-data/ram/security-credentials/", nil)
	role := firstField(roleRaw)
	return HostInfo{
		Cloud:      CloudAliyun,
		Region:     region,
		InstanceID: id,
		HasRole:    roleOK && role != "",
		RoleName:   role,
	}, true
}

func (d *Detector) probeAWS(ctx context.Context) (HostInfo, bool) {
	if d.awsURL == "" {
		return HostInfo{}, false
	}
	headers := map[string]string{}
	if token := d.fetchAWSIMDSv2Token(ctx); token != "" {
		headers["X-aws-ec2-metadata-token"] = token
	}
	id, ok := d.getText(ctx, d.awsURL+"/latest/meta-data/instance-id", headers)
	if !ok || id == "" {
		return HostInfo{}, false
	}
	region, _ := d.getText(ctx, d.awsURL+"/latest/meta-data/placement/region", headers)
	roleRaw, roleOK := d.getText(ctx, d.awsURL+"/latest/meta-data/iam/security-credentials/", headers)
	role := firstField(roleRaw)
	return HostInfo{
		Cloud:      CloudAWS,
		Region:     region,
		InstanceID: id,
		HasRole:    roleOK && role != "",
		RoleName:   role,
	}, true
}

func (d *Detector) fetchAWSIMDSv2Token(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, d.awsURL+"/latest/api/token", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "60")
	resp, err := d.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func (d *Detector) getText(ctx context.Context, url string, headers map[string]string) (string, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", false
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func (d *Detector) detectFromDMI() string {
	if d.dmiPath == "" {
		return CloudUnknown
	}
	raw, err := os.ReadFile(d.dmiPath)
	if err != nil {
		return CloudUnknown
	}
	vendor := strings.ToLower(strings.TrimSpace(string(raw)))
	switch {
	case strings.Contains(vendor, "tencent"):
		return CloudTencent
	case strings.Contains(vendor, "alibaba") || strings.Contains(vendor, "aliyun"):
		return CloudAliyun
	case strings.Contains(vendor, "amazon"):
		return CloudAWS
	default:
		return CloudUnknown
	}
}

func firstField(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}
