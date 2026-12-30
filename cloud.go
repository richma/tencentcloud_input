package tencentcloud

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"flashcat.cloud/categraf/config"
	"flashcat.cloud/categraf/inputs"
	"flashcat.cloud/categraf/types"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/collector"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/envdetect"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/aliyun"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/aws"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/tencent"
	internalTypes "flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	inputName = "tencentcloud"

	defaultTimeout           = 10 * time.Second
	defaultGatherTimeout     = 50 * time.Second
	defaultDiscoveryCacheTTL = 15 * time.Minute
)

type (
	// TencentCloud is the unified multi-cloud native Categraf input plugin
	// supporting Tencent Cloud (GetMonitorData), Alibaba Cloud (DescribeMetricLast),
	// and AWS CloudWatch (GetMetricData).
	TencentCloud struct {
		config.PluginConfig

		Instances []*Instance `toml:"instances"`
	}

	// Credential holds account-level authentication and endpoint settings.
	// Field aliases accommodate Tencent Cloud, Alibaba Cloud, and AWS conventions.
	Credential struct {
		// Cloud vendor: "tencent" (default), "aliyun", or "aws".
		Cloud string `toml:"cloud"`
		// Account alias emitted as the "account" label for multi-project isolation.
		Account string `toml:"account"`

		// Tencent Cloud credentials
		SecretID     string `toml:"secret_id"`
		SecretKey    string `toml:"secret_key"`
		SecretIDEnv  string `toml:"secret_id_env"`
		SecretKeyEnv string `toml:"secret_key_env"`

		// Alibaba Cloud / AWS credentials
		AccessKeyID        string `toml:"access_key_id"`
		AccessKeySecret    string `toml:"access_key_secret"`
		SecretAccessKey    string `toml:"secret_access_key"`
		AccessKeyIDEnv     string `toml:"access_key_id_env"`
		AccessKeySecretEnv string `toml:"access_key_secret_env"`

		// Optional STS temporary session token
		Token string `toml:"token"`

		// Zero-secret cloud host metadata role (CVM CAM role / ECS RAM role / EC2 IMDSv2 IAM role)
		UseInstanceRole bool   `toml:"use_instance_role"`
		UseCVMRole      bool   `toml:"use_cvm_role"`
		RoleName        string `toml:"role_name"`
		CVMRoleName     string `toml:"cvm_role_name"`

		// Target regions (single "region" is supported as a convenience alias)
		Regions []string `toml:"regions"`
		Region  string   `toml:"region"`

		// Auto-adaptation controls:
		// AuthMode: "auto" (static creds if set, else host role when running on same cloud),
		//           "role" (force instance metadata role), or "static" (default when unset).
		AuthMode string `toml:"auth_mode"`
		// EndpointMode: "auto" (internal endpoint when host cloud matches, public otherwise),
		//               "internal", or "public" (default when unset).
		EndpointMode string `toml:"endpoint_mode"`
		// AutoSkipUnconfigured gracefully skips this cloud instance when neither credentials
		// nor a matching host instance role are available, preventing startup failure in
		// unified multi-cloud template deployments.
		AutoSkipUnconfigured bool `toml:"auto_skip_unconfigured"`

		Endpoint            string            `toml:"endpoint"`
		UseInternalEndpoint bool              `toml:"use_internal_endpoint"`
		CustomEndpoints     map[string]string `toml:"custom_endpoints"`
	}

	// StaticTargetConfig declares one explicit resource target (bypassing auto-discovery).
	StaticTargetConfig struct {
		Region       string            `toml:"region"`
		InstanceID   string            `toml:"instance_id"`
		InstanceName string            `toml:"instance_name"`
		Namespace    string            `toml:"namespace"`
		Dimensions   map[string]string `toml:"dimensions"`
	}

	// ServiceConfig declares one cloud product to collect under an account instance.
	ServiceConfig struct {
		Service       string               `toml:"service"`
		Regions       []string             `toml:"regions"`
		Namespace     string               `toml:"namespace"`
		Metrics       []string             `toml:"metrics"`
		CustomMetrics map[string]string    `toml:"custom_metrics"`
		Targets       []StaticTargetConfig `toml:"targets"`
		Period        int64                `toml:"period"`
		QueryWindow   config.Duration      `toml:"query_window"`
	}

	// Instance represents one cloud account scraping block in conf/input.tencentcloud/*.toml.
	Instance struct {
		config.InstanceConfig
		Credential

		Services []*ServiceConfig `toml:"services"`

		// MetricPrefix defaults to "cloud", producing metrics named cloud_<cloud>_<service>_<suffix>.
		MetricPrefix string `toml:"metric_prefix"`

		Period            config.Duration `toml:"period"`
		QueryWindow       config.Duration `toml:"query_window"`
		Delay             config.Duration `toml:"delay"`
		RateLimit         int             `toml:"ratelimit"`
		Concurrency       int             `toml:"concurrency"`
		BatchSize         int             `toml:"batch_size"`
		MaxRetries        int             `toml:"max_retries"`
		DiscoveryCacheTTL config.Duration `toml:"discovery_cache_ttl"`
		Timeout           config.Duration `toml:"timeout"`
		GatherTimeout     config.Duration `toml:"gather_timeout"`

		FallbackSingle    *bool `toml:"fallback_single"`
		EnrichExtraLabels bool  `toml:"enrich_extra_labels"`
		UseCloudTimestamp bool  `toml:"use_cloud_timestamp"`

		engine  *collector.Engine  `toml:"-"`
		baseCtx context.Context    `toml:"-"`
		cancel  context.CancelFunc `toml:"-"`
	}
)

func init() {
	inputs.Add(inputName, func() inputs.Input {
		return &TencentCloud{}
	})
}

func (t *TencentCloud) Clone() inputs.Input {
	return &TencentCloud{}
}

func (t *TencentCloud) Name() string {
	return inputName
}

func (t *TencentCloud) GetInstances() []inputs.Instance {
	ret := make([]inputs.Instance, len(t.Instances))
	for i := range t.Instances {
		ret[i] = t.Instances[i]
	}
	return ret
}

func (t *TencentCloud) Drop() {
	for _, ins := range t.Instances {
		if ins != nil {
			ins.Drop()
		}
	}
}

var (
	_ inputs.SampleGatherer  = new(Instance)
	_ inputs.Dropper         = new(Instance)
	_ inputs.Input           = new(TencentCloud)
	_ inputs.InstancesGetter = new(TencentCloud)
	_ inputs.Dropper         = new(TencentCloud)
)

// Init validates the account block, constructs the matching cloud provider driver,
// and initializes the collection engine.
func (ins *Instance) Init() error {
	if ins == nil {
		return types.ErrInstancesEmpty
	}

	cloud := strings.ToLower(strings.TrimSpace(ins.Cloud))
	if cloud == "" {
		cloud = "tencent"
	}
	ins.Cloud = cloud

	if strings.TrimSpace(ins.Region) != "" {
		ins.Regions = append(ins.Regions, strings.TrimSpace(ins.Region))
	}
	ins.Regions = dedupeStrings(ins.Regions)
	if len(ins.Regions) == 0 {
		return types.ErrInstancesEmpty
	}
	if len(ins.Services) == 0 {
		return fmt.Errorf("tencentcloud: at least one [[instances.services]] entry is required")
	}

	ins.Account = expandEnvString(strings.TrimSpace(ins.Account))
	if ins.Account == "" {
		ins.Account = cloud + "-default"
	}
	if ins.Timeout <= 0 {
		ins.Timeout = config.Duration(defaultTimeout)
	}
	if ins.GatherTimeout <= 0 {
		ins.GatherTimeout = config.Duration(defaultGatherTimeout)
	}
	if ins.DiscoveryCacheTTL <= 0 {
		ins.DiscoveryCacheTTL = config.Duration(defaultDiscoveryCacheTTL)
	}
	if ins.FallbackSingle == nil {
		v := true
		ins.FallbackSingle = &v
	}

	prov, err := ins.buildProvider()
	if err != nil {
		return err
	}
	if prov == nil {
		// Gracefully skipped via auto_skip_unconfigured=true.
		return types.ErrInstancesEmpty
	}

	plans := make([]*collector.ServicePlan, 0, len(ins.Services))
	for _, svc := range ins.Services {
		if svc == nil {
			continue
		}
		staticTargets := make([]internalTypes.ServiceTarget, 0, len(svc.Targets))
		for _, st := range svc.Targets {
			dims := make(map[string]string, len(st.Dimensions))
			for k, v := range st.Dimensions {
				dims[k] = expandEnvString(strings.TrimSpace(v))
			}
			staticTargets = append(staticTargets, internalTypes.ServiceTarget{
				Region:       expandEnvString(strings.TrimSpace(st.Region)),
				InstanceID:   expandEnvString(strings.TrimSpace(st.InstanceID)),
				InstanceName: expandEnvString(strings.TrimSpace(st.InstanceName)),
				Namespace:    expandEnvString(strings.TrimSpace(st.Namespace)),
				Dimensions:   dims,
			})
		}
		plans = append(plans, &collector.ServicePlan{
			Service:       svc.Service,
			Regions:       dedupeStrings(svc.Regions),
			Namespace:     strings.TrimSpace(svc.Namespace),
			Metrics:       svc.Metrics,
			CustomMetrics: svc.CustomMetrics,
			Targets:       staticTargets,
			Period:        svc.Period,
			QueryWindow:   time.Duration(svc.QueryWindow),
		})
	}

	engine, err := collector.NewEngine(collector.EngineConfig{
		Cloud:             ins.Cloud,
		Account:           ins.Account,
		Regions:           ins.Regions,
		Services:          plans,
		Provider:          prov,
		BaseLabels:        ins.Labels,
		MetricPrefix:      ins.MetricPrefix,
		Period:            time.Duration(ins.Period),
		QueryWindow:       time.Duration(ins.QueryWindow),
		Delay:             time.Duration(ins.Delay),
		Concurrency:       ins.Concurrency,
		BatchSize:         ins.BatchSize,
		FallbackSingle:    *ins.FallbackSingle,
		EnrichExtraLabels: ins.EnrichExtraLabels,
		UseCloudTimestamp: ins.UseCloudTimestamp,
	})
	if err != nil {
		prov.Close()
		return err
	}

	ins.baseCtx, ins.cancel = context.WithCancel(context.Background())
	ins.engine = engine

	slog.Info("initialized cloud monitor input",
		"cloud", ins.Cloud,
		"account", ins.Account,
		"regions", strings.Join(ins.Regions, ","),
		"services", len(plans),
		"use_instance_role", ins.useRole(),
		"internal_endpoint", ins.UseInternalEndpoint,
	)
	return nil
}

// Gather executes one collection cycle and pushes samples into Categraf's SampleList.
func (ins *Instance) Gather(slist *types.SampleList) {
	if ins.engine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ins.baseCtx, time.Duration(ins.GatherTimeout))
	defer cancel()

	ins.engine.Collect(ctx, time.Now(), func(s internalTypes.Sample) {
		slist.PushFront(types.NewSample("", s.Name, s.Value, s.Labels).SetTime(s.Timestamp))
	})
}

// Drop cancels in-flight requests and releases provider resources gracefully.
func (ins *Instance) Drop() {
	if ins.cancel != nil {
		ins.cancel()
	}
	if ins.engine != nil {
		ins.engine.Close()
	}
}

func (ins *Instance) useRole() bool {
	return ins.UseInstanceRole || ins.UseCVMRole
}

func (ins *Instance) roleName() string {
	if strings.TrimSpace(ins.RoleName) != "" {
		return strings.TrimSpace(ins.RoleName)
	}
	return strings.TrimSpace(ins.CVMRoleName)
}

func (ins *Instance) resolveRuntimeModes(hasStaticCreds bool) (useRole bool, roleName string, useInternal bool, skip bool) {
	authMode := strings.ToLower(strings.TrimSpace(ins.AuthMode))
	endpointMode := strings.ToLower(strings.TrimSpace(ins.EndpointMode))

	var host envdetect.HostInfo
	needHostProbe := authMode == "auto" || endpointMode == "auto"
	if needHostProbe {
		host = envdetect.DetectCached(context.Background())
	}

	// 1. Resolve endpoint mode (internal vs public)
	switch endpointMode {
	case "internal":
		useInternal = true
	case "public":
		useInternal = false
	case "auto":
		useInternal = (host.Cloud == ins.Cloud)
	default:
		useInternal = ins.UseInternalEndpoint
	}

	// 2. Resolve auth mode (static vs instance role)
	roleName = ins.roleName()
	switch authMode {
	case "role":
		useRole = true
	case "static":
		useRole = false
	case "auto":
		if hasStaticCreds {
			useRole = false
		} else if host.Cloud == ins.Cloud && host.HasRole {
			useRole = true
			if roleName == "" {
				roleName = host.RoleName
			}
		}
	default:
		useRole = ins.useRole()
	}

	// 3. Auto-skip unconfigured clouds gracefully if opted in
	if !useRole && !hasStaticCreds && ins.AutoSkipUnconfigured {
		slog.Info("skipping unconfigured cloud instance (no credentials or matching host role)",
			"cloud", ins.Cloud,
			"account", ins.Account,
			"detected_host_cloud", host.Cloud,
		)
		return false, "", useInternal, true
	}

	return useRole, roleName, useInternal, false
}

func (ins *Instance) buildProvider() (provider.Provider, error) {
	endpoints := make(map[string]string, len(ins.CustomEndpoints)+1)
	for k, v := range ins.CustomEndpoints {
		endpoints[k] = v
	}

	switch ins.Cloud {
	case "tencent":
		if strings.TrimSpace(ins.Endpoint) != "" {
			endpoints["monitor"] = strings.TrimSpace(ins.Endpoint)
		}
		rateLimit := ins.RateLimit
		if rateLimit <= 0 {
			rateLimit = 15
		}
		secretID := firstNonEmpty(
			resolveSecret(ins.SecretID, ins.SecretIDEnv),
			resolveSecret(ins.AccessKeyID, ins.AccessKeyIDEnv),
		)
		secretKey := firstNonEmpty(
			resolveSecret(ins.SecretKey, ins.SecretKeyEnv),
			resolveSecret(ins.AccessKeySecret, ins.AccessKeySecretEnv),
		)
		useRole, roleName, useInternal, skip := ins.resolveRuntimeModes(secretID != "" && secretKey != "")
		if skip {
			return nil, nil
		}
		if !useRole && (secretID == "" || secretKey == "") {
			return nil, fmt.Errorf("tencentcloud: account %q requires secret_id and secret_key", ins.Account)
		}
		ins.UseInternalEndpoint = useInternal
		return tencent.New(tencent.Config{
			SecretID:            secretID,
			SecretKey:           secretKey,
			Token:               resolveSecret(ins.Token, ""),
			UseCVMRole:          useRole,
			CVMRoleName:         roleName,
			DefaultRegion:       ins.Regions[0],
			UseInternalEndpoint: useInternal,
			CustomEndpoints:     endpoints,
			Timeout:             time.Duration(ins.Timeout),
			RateLimit:           rateLimit,
			MaxRetries:          ins.MaxRetries,
			DiscoveryCacheTTL:   time.Duration(ins.DiscoveryCacheTTL),
		})

	case "aliyun":
		ak := firstNonEmpty(
			resolveSecret(ins.AccessKeyID, ins.AccessKeyIDEnv),
			resolveSecret(ins.SecretID, ins.SecretIDEnv),
		)
		sk := firstNonEmpty(
			resolveSecret(ins.AccessKeySecret, ins.AccessKeySecretEnv),
			resolveSecret(ins.SecretKey, ins.SecretKeyEnv),
		)
		useRole, roleName, useInternal, skip := ins.resolveRuntimeModes(ak != "" && sk != "")
		if skip {
			return nil, nil
		}
		if !useRole && (ak == "" || sk == "") {
			return nil, fmt.Errorf("tencentcloud: aliyun account %q requires access_key_id and access_key_secret", ins.Account)
		}
		ins.UseInternalEndpoint = useInternal
		return aliyun.New(aliyun.Config{
			AccessKeyID:         ak,
			AccessKeySecret:     sk,
			SecurityToken:       resolveSecret(ins.Token, ""),
			UseInstanceRole:     useRole,
			RoleName:            roleName,
			UseInternalEndpoint: useInternal,
			Endpoint:            ins.Endpoint,
			CustomEndpoints:     endpoints,
			Timeout:             time.Duration(ins.Timeout),
			RateLimit:           ins.RateLimit,
			MaxRetries:          ins.MaxRetries,
			DiscoveryCacheTTL:   time.Duration(ins.DiscoveryCacheTTL),
		})

	case "aws":
		if strings.TrimSpace(ins.Endpoint) != "" {
			endpoints["monitoring"] = strings.TrimSpace(ins.Endpoint)
		}
		ak := firstNonEmpty(
			resolveSecret(ins.AccessKeyID, ins.AccessKeyIDEnv),
			resolveSecret(ins.SecretID, ins.SecretIDEnv),
		)
		sk := firstNonEmpty(
			resolveSecret(ins.SecretAccessKey, ins.AccessKeySecretEnv),
			resolveSecret(ins.AccessKeySecret, ins.AccessKeySecretEnv),
			resolveSecret(ins.SecretKey, ins.SecretKeyEnv),
		)
		useRole, roleName, _, skip := ins.resolveRuntimeModes(ak != "" && sk != "")
		if skip {
			return nil, nil
		}
		if !useRole && (ak == "" || sk == "") {
			return nil, fmt.Errorf("tencentcloud: aws account %q requires access_key_id and secret_access_key", ins.Account)
		}
		return aws.New(aws.Config{
			AccessKeyID:       ak,
			SecretAccessKey:   sk,
			SessionToken:      resolveSecret(ins.Token, ""),
			UseInstanceRole:   useRole,
			RoleName:          roleName,
			CustomEndpoints:   endpoints,
			Timeout:           time.Duration(ins.Timeout),
			RateLimit:         ins.RateLimit,
			MaxRetries:        ins.MaxRetries,
			DiscoveryCacheTTL: time.Duration(ins.DiscoveryCacheTTL),
		})

	default:
		return nil, fmt.Errorf("tencentcloud: unsupported cloud %q (supported: tencent, aliyun, aws)", ins.Cloud)
	}
}

func resolveSecret(direct, envName string) string {
	val := expandEnvString(strings.TrimSpace(direct))
	if val != "" {
		return val
	}
	if envName != "" {
		return strings.TrimSpace(os.Getenv(strings.TrimSpace(envName)))
	}
	return ""
}

func expandEnvString(s string) string {
	if strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}") && len(s) > 3 {
		return strings.TrimSpace(os.Getenv(s[2 : len(s)-1]))
	}
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
