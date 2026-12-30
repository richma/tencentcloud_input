package discovery

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/tc3"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

const (
	cvmVersion    = "2017-03-12"
	cdbVersion    = "2017-03-20"
	redisVersion  = "2018-04-12"
	clbVersion    = "2018-03-17"
	ckafkaVersion = "2019-08-19"

	defaultPageLimit = 100
	defaultCacheTTL  = 15 * time.Minute
)

type cachedEntry struct {
	targets []types.ServiceTarget
	builtAt time.Time
}

// Discoverer resolves live Tencent Cloud resource inventories by (service, region),
// preserving exact Tencent Cloud Monitor dimension conventions per service
// while adding in-memory TTL caching and stale-cache fallback for long-running Categraf agents.
type Discoverer struct {
	client   *tc3.Client
	cacheTTL time.Duration

	mu    sync.RWMutex
	cache map[string]*cachedEntry // key = service + "::" + region
}

// New creates a Discoverer backed by the provided TC3 client.
func New(client *tc3.Client, cacheTTL time.Duration) *Discoverer {
	if cacheTTL <= 0 {
		cacheTTL = defaultCacheTTL
	}
	return &Discoverer{
		client:   client,
		cacheTTL: cacheTTL,
		cache:    make(map[string]*cachedEntry),
	}
}

// Supports reports whether built-in auto-discovery is implemented for service.
func Supports(service string) bool {
	switch strings.ToLower(strings.TrimSpace(service)) {
	case "cvm", "cdb", "redis", "clb", "ckafka":
		return true
	default:
		return false
	}
}

// Discover returns all monitorable instances for (service, region), serving from
// cache while fresh and refreshing via Tencent Cloud Describe* APIs when stale.
// On transient refresh errors, stale cached targets are returned along with the error
// so Nightingale V9 graphs do not drop out during control-plane blips.
func (d *Discoverer) Discover(ctx context.Context, service, region string) ([]types.ServiceTarget, int, error) {
	svc := strings.ToLower(strings.TrimSpace(service))
	reg := strings.TrimSpace(region)
	key := svc + "::" + reg

	d.mu.RLock()
	if entry, ok := d.cache[key]; ok && time.Since(entry.builtAt) < d.cacheTTL {
		out := cloneTargets(entry.targets)
		d.mu.RUnlock()
		return out, 0, nil
	}
	d.mu.RUnlock()

	targets, reqCount, err := d.fetchService(ctx, svc, reg)
	if err != nil {
		d.mu.RLock()
		if entry, ok := d.cache[key]; ok && len(entry.targets) > 0 {
			out := cloneTargets(entry.targets)
			d.mu.RUnlock()
			return out, reqCount, err
		}
		d.mu.RUnlock()
		return nil, reqCount, err
	}

	d.mu.Lock()
	d.cache[key] = &cachedEntry{
		targets: targets,
		builtAt: time.Now(),
	}
	d.mu.Unlock()

	return cloneTargets(targets), reqCount, nil
}

// Invalidate clears all cached inventories.
func (d *Discoverer) Invalidate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cache = make(map[string]*cachedEntry)
}

func (d *Discoverer) fetchService(ctx context.Context, svc, region string) ([]types.ServiceTarget, int, error) {
	switch svc {
	case "cvm":
		return d.discoverCVM(ctx, region)
	case "cdb":
		return d.discoverCDB(ctx, region)
	case "redis":
		return d.discoverRedis(ctx, region)
	case "clb":
		return d.discoverCLB(ctx, region)
	case "ckafka":
		return d.discoverCKafka(ctx, region)
	default:
		return nil, 0, fmt.Errorf("discovery: unsupported tencent service %q", svc)
	}
}

func (d *Discoverer) discoverCVM(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	type cvmReq struct {
		Offset int `json:"Offset"`
		Limit  int `json:"Limit"`
	}
	type cvmResp struct {
		TotalCount  int `json:"TotalCount"`
		InstanceSet []struct {
			InstanceID         string   `json:"InstanceId"`
			InstanceName       string   `json:"InstanceName"`
			InstanceState      string   `json:"InstanceState"`
			PrivateIPAddresses []string `json:"PrivateIpAddresses"`
			PublicIPAddresses  []string `json:"PublicIpAddresses"`
			Placement          struct {
				Zone string `json:"Zone"`
			} `json:"Placement"`
			VirtualPrivateCloud struct {
				VpcID string `json:"VpcId"`
			} `json:"VirtualPrivateCloud"`
		} `json:"InstanceSet"`
	}

	var result []types.ServiceTarget
	totalReqs := 0
	for offset := 0; ; offset += defaultPageLimit {
		var resp cvmResp
		n, err := d.client.CallWithRegion(ctx, "cvm", cvmVersion, "DescribeInstances", region, cvmReq{
			Offset: offset,
			Limit:  defaultPageLimit,
		}, &resp)
		totalReqs += n
		if err != nil {
			return nil, totalReqs, err
		}
		for _, ins := range resp.InstanceSet {
			if ins.InstanceID == "" || strings.EqualFold(ins.InstanceState, "TERMINATED") {
				continue
			}
			extra := compactMap(map[string]string{
				"private_ip": firstOrEmpty(ins.PrivateIPAddresses),
				"public_ip":  firstOrEmpty(ins.PublicIPAddresses),
				"zone":       ins.Placement.Zone,
				"vpc_id":     ins.VirtualPrivateCloud.VpcID,
			})
			result = append(result, types.ServiceTarget{
				Region:       region,
				InstanceID:   ins.InstanceID,
				InstanceName: nonEmpty(ins.InstanceName, ins.InstanceID),
				Namespace:    "QCE/CVM",
				Dimensions:   map[string]string{"InstanceId": ins.InstanceID},
				ExtraLabels:  extra,
			})
		}
		if len(resp.InstanceSet) < defaultPageLimit || (resp.TotalCount > 0 && offset+len(resp.InstanceSet) >= resp.TotalCount) {
			break
		}
	}
	return result, totalReqs, nil
}

// discoverCDB discovers TencentDB MySQL instances with BOTH InstanceId and InstanceType
// dimensions (1=master, 2=dr, 3=ro, 4=second-dr), matching lib/discovery.py:_cdb.
func (d *Discoverer) discoverCDB(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	type cdbReq struct {
		Offset int `json:"Offset"`
		Limit  int `json:"Limit"`
	}
	type cdbResp struct {
		TotalCount int `json:"TotalCount"`
		Items      []struct {
			InstanceID    string `json:"InstanceId"`
			InstanceName  string `json:"InstanceName"`
			Vip           string `json:"Vip"`
			Vport         int    `json:"Vport"`
			Zone          string `json:"Zone"`
			UniqVpcID     string `json:"UniqVpcId"`
			EngineVersion string `json:"EngineVersion"`
			InstanceType  int    `json:"InstanceType"` // 1=主机 2=从机 3=只读 4=第二从机
			Status        int    `json:"Status"`       // 5=已隔离
		} `json:"Items"`
	}

	var result []types.ServiceTarget
	totalReqs := 0
	for offset := 0; ; offset += defaultPageLimit {
		var resp cdbResp
		n, err := d.client.CallWithRegion(ctx, "cdb", cdbVersion, "DescribeDBInstances", region, cdbReq{
			Offset: offset,
			Limit:  defaultPageLimit,
		}, &resp)
		totalReqs += n
		if err != nil {
			return nil, totalReqs, err
		}
		for _, item := range resp.Items {
			if item.InstanceID == "" || item.Status == 5 {
				continue
			}
			instType := item.InstanceType
			if instType <= 0 {
				instType = 1
			}
			role := "master"
			switch instType {
			case 2:
				role = "dr"
			case 3:
				role = "ro"
			case 4:
				role = "dr2"
			}
			port := ""
			if item.Vport > 0 {
				port = strconv.Itoa(item.Vport)
			}
			extra := compactMap(map[string]string{
				"private_ip":     item.Vip,
				"port":           port,
				"zone":           item.Zone,
				"vpc_id":         item.UniqVpcID,
				"instance_role":  role,
				"engine_version": item.EngineVersion,
			})
			result = append(result, types.ServiceTarget{
				Region:       region,
				InstanceID:   item.InstanceID,
				InstanceName: nonEmpty(item.InstanceName, item.InstanceID),
				Namespace:    "QCE/CDB",
				Dimensions: map[string]string{
					"InstanceId":   item.InstanceID,
					"InstanceType": strconv.Itoa(instType),
				},
				ExtraLabels: extra,
			})
		}
		if len(resp.Items) < defaultPageLimit || (resp.TotalCount > 0 && offset+len(resp.Items) >= resp.TotalCount) {
			break
		}
	}
	return result, totalReqs, nil
}

// discoverRedis uses namespace QCE/REDIS_MEM and lowercase dimension "instanceid",
// matching lib/discovery.py:_redis.
func (d *Discoverer) discoverRedis(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	type redisReq struct {
		Offset int `json:"Offset"`
		Limit  int `json:"Limit"`
	}
	type redisResp struct {
		TotalCount  int `json:"TotalCount"`
		InstanceSet []struct {
			InstanceID   string `json:"InstanceId"`
			InstanceName string `json:"InstanceName"`
			WanIP        string `json:"WanIp"`
			Port         int    `json:"Port"`
			UniqVpcID    string `json:"UniqVpcId"`
			ZoneID       int    `json:"ZoneId"`
			Status       int    `json:"Status"`
		} `json:"InstanceSet"`
	}

	var result []types.ServiceTarget
	totalReqs := 0
	for offset := 0; ; offset += defaultPageLimit {
		var resp redisResp
		n, err := d.client.CallWithRegion(ctx, "redis", redisVersion, "DescribeInstances", region, redisReq{
			Offset: offset,
			Limit:  defaultPageLimit,
		}, &resp)
		totalReqs += n
		if err != nil {
			return nil, totalReqs, err
		}
		for _, item := range resp.InstanceSet {
			if item.InstanceID == "" || item.Status < 0 {
				continue
			}
			port := ""
			if item.Port > 0 {
				port = strconv.Itoa(item.Port)
			}
			extra := compactMap(map[string]string{
				"private_ip": item.WanIP,
				"port":       port,
				"vpc_id":     item.UniqVpcID,
			})
			result = append(result, types.ServiceTarget{
				Region:       region,
				InstanceID:   item.InstanceID,
				InstanceName: nonEmpty(item.InstanceName, item.InstanceID),
				Namespace:    "QCE/REDIS_MEM",
				Dimensions:   map[string]string{"instanceid": item.InstanceID},
				ExtraLabels:  extra,
			})
		}
		if len(resp.InstanceSet) < defaultPageLimit || (resp.TotalCount > 0 && offset+len(resp.InstanceSet) >= resp.TotalCount) {
			break
		}
	}
	return result, totalReqs, nil
}

// discoverCLB distinguishes public (OPEN -> QCE/LB_PUBLIC + loadBalancerId) and
// internal (INTERNAL -> QCE/LB_PRIVATE + vip + vpcId) LBs, matching lib/discovery.py:_clb.
func (d *Discoverer) discoverCLB(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	type clbReq struct {
		Offset int `json:"Offset"`
		Limit  int `json:"Limit"`
	}
	type clbResp struct {
		TotalCount      int `json:"TotalCount"`
		LoadBalancerSet []struct {
			LoadBalancerID   string   `json:"LoadBalancerId"`
			LoadBalancerName string   `json:"LoadBalancerName"`
			LoadBalancerType string   `json:"LoadBalancerType"`
			LoadBalancerVips []string `json:"LoadBalancerVips"`
			VpcID            string   `json:"VpcId"`
		} `json:"LoadBalancerSet"`
	}

	var result []types.ServiceTarget
	totalReqs := 0
	for offset := 0; ; offset += defaultPageLimit {
		var resp clbResp
		n, err := d.client.CallWithRegion(ctx, "clb", clbVersion, "DescribeLoadBalancers", region, clbReq{
			Offset: offset,
			Limit:  defaultPageLimit,
		}, &resp)
		totalReqs += n
		if err != nil {
			return nil, totalReqs, err
		}
		for _, lb := range resp.LoadBalancerSet {
			if lb.LoadBalancerID == "" {
				continue
			}
			vip := firstOrEmpty(lb.LoadBalancerVips)
			var dims map[string]string
			var ns string
			if strings.EqualFold(lb.LoadBalancerType, "OPEN") {
				ns = "QCE/LB_PUBLIC"
				dims = map[string]string{"loadBalancerId": lb.LoadBalancerID}
			} else {
				if vip == "" {
					continue
				}
				ns = "QCE/LB_PRIVATE"
				dims = map[string]string{"vip": vip}
				if lb.VpcID != "" {
					dims["vpcId"] = lb.VpcID
				}
			}
			extra := compactMap(map[string]string{
				"vip":           vip,
				"vpc_id":        lb.VpcID,
				"instance_role": strings.ToLower(lb.LoadBalancerType),
			})
			result = append(result, types.ServiceTarget{
				Region:       region,
				InstanceID:   lb.LoadBalancerID,
				InstanceName: nonEmpty(lb.LoadBalancerName, lb.LoadBalancerID),
				Namespace:    ns,
				Dimensions:   dims,
				ExtraLabels:  extra,
			})
		}
		if len(resp.LoadBalancerSet) < defaultPageLimit || (resp.TotalCount > 0 && offset+len(resp.LoadBalancerSet) >= resp.TotalCount) {
			break
		}
	}
	return result, totalReqs, nil
}

// discoverCKafka uses namespace QCE/CKAFKA and camelCase dimension "instanceId",
// matching lib/discovery.py:_ckafka.
func (d *Discoverer) discoverCKafka(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	type ckafkaReq struct {
		Offset int `json:"Offset"`
		Limit  int `json:"Limit"`
	}
	type ckafkaResp struct {
		Result struct {
			TotalCount   int `json:"TotalCount"`
			InstanceList []struct {
				InstanceID   string `json:"InstanceId"`
				InstanceName string `json:"InstanceName"`
				Vip          string `json:"Vip"`
				Vport        string `json:"Vport"`
				VpcID        string `json:"VpcId"`
				Status       int    `json:"Status"`
			} `json:"InstanceList"`
		} `json:"Result"`
	}

	var result []types.ServiceTarget
	totalReqs := 0
	for offset := 0; ; offset += defaultPageLimit {
		var resp ckafkaResp
		n, err := d.client.CallWithRegion(ctx, "ckafka", ckafkaVersion, "DescribeInstances", region, ckafkaReq{
			Offset: offset,
			Limit:  defaultPageLimit,
		}, &resp)
		totalReqs += n
		if err != nil {
			return nil, totalReqs, err
		}
		list := resp.Result.InstanceList
		for _, item := range list {
			if item.InstanceID == "" || item.Status == 2 {
				continue
			}
			extra := compactMap(map[string]string{
				"private_ip": item.Vip,
				"port":       item.Vport,
				"vpc_id":     item.VpcID,
			})
			result = append(result, types.ServiceTarget{
				Region:       region,
				InstanceID:   item.InstanceID,
				InstanceName: nonEmpty(item.InstanceName, item.InstanceID),
				Namespace:    "QCE/CKAFKA",
				Dimensions:   map[string]string{"instanceId": item.InstanceID},
				ExtraLabels:  extra,
			})
		}
		if len(list) < defaultPageLimit || (resp.Result.TotalCount > 0 && offset+len(list) >= resp.Result.TotalCount) {
			break
		}
	}
	return result, totalReqs, nil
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

func nonEmpty(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return strings.TrimSpace(primary)
	}
	return strings.TrimSpace(fallback)
}

func firstOrEmpty(ss []string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}
