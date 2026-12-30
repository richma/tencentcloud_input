package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/tc3"
)

func TestDiscoverAllServicesDimensionsAndCaching(t *testing.T) {
	var cvmCalls, cdbCalls, clbCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := r.Header.Get("X-TC-Action")
		switch action {
		case "DescribeInstances":
			cvmCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"TotalCount": 2,
					"InstanceSet": []map[string]any{
						{
							"InstanceId":         "ins-001",
							"InstanceName":       "game-server-01",
							"InstanceState":      "RUNNING",
							"PrivateIpAddresses": []string{"10.0.1.10"},
							"PublicIpAddresses":  []string{"1.2.3.4"},
							"Placement":          map[string]any{"Zone": "ap-guangzhou-3"},
						},
						{
							"InstanceId":    "ins-terminated",
							"InstanceName":  "old-host",
							"InstanceState": "TERMINATED",
						},
					},
				},
			})
		case "DescribeDBInstances":
			cdbCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"TotalCount": 1,
					"Items": []map[string]any{
						{
							"InstanceId":    "cdb-00000001",
							"InstanceName":  "prod-mysql-01",
							"Vip":           "10.0.2.10",
							"Vport":         3306,
							"Zone":          "ap-guangzhou-6",
							"EngineVersion": "8.0",
							"InstanceType":  1,
							"Status":        1,
						},
					},
				},
			})
		case "DescribeLoadBalancers":
			clbCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"TotalCount": 2,
					"LoadBalancerSet": []map[string]any{
						{
							"LoadBalancerId":   "lb-pub-1",
							"LoadBalancerName": "clb-public",
							"LoadBalancerType": "OPEN",
							"LoadBalancerVips": []string{"1.2.3.5"},
						},
						{
							"LoadBalancerId":   "lb-priv-1",
							"LoadBalancerName": "clb-internal",
							"LoadBalancerType": "INTERNAL",
							"LoadBalancerVips": []string{"10.3.1.20"},
							"VpcId":            "vpc-abc123",
						},
					},
				},
			})
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tcClient, err := tc3.NewClient(tc3.ClientConfig{
		Provider: tc3.StaticCredentialProvider{
			Creds: tc3.Credentials{SecretID: "AK", SecretKey: "SK"},
		},
		Region: "ap-guangzhou",
		CustomEndpoints: map[string]string{
			"cvm": srv.URL,
			"cdb": srv.URL,
			"clb": srv.URL,
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer tcClient.Close()

	disc := New(tcClient, time.Minute)

	// 1. CVM discovery + cache hit check
	cvmTargets, reqs, err := disc.Discover(context.Background(), "cvm", "ap-guangzhou")
	if err != nil {
		t.Fatalf("Discover(cvm): %v", err)
	}
	if reqs != 1 || len(cvmTargets) != 1 || cvmTargets[0].Dimensions["InstanceId"] != "ins-001" {
		t.Fatalf("unexpected CVM targets: reqs=%d targets=%+v", reqs, cvmTargets)
	}
	_, reqs2, err := disc.Discover(context.Background(), "cvm", "ap-guangzhou")
	if err != nil || reqs2 != 0 || cvmCalls.Load() != 1 {
		t.Fatalf("expected cache hit, got reqs=%d calls=%d err=%v", reqs2, cvmCalls.Load(), err)
	}

	// 2. CDB must carry both InstanceId and InstanceType
	cdbTargets, _, err := disc.Discover(context.Background(), "cdb", "ap-guangzhou")
	if err != nil {
		t.Fatalf("Discover(cdb): %v", err)
	}
	if len(cdbTargets) != 1 || cdbCalls.Load() != 1 ||
		cdbTargets[0].Dimensions["InstanceId"] != "cdb-00000001" ||
		cdbTargets[0].Dimensions["InstanceType"] != "1" {
		t.Fatalf("unexpected CDB target dimensions: %+v", cdbTargets)
	}

	// 3. CLB must split OPEN -> QCE/LB_PUBLIC(loadBalancerId) and INTERNAL -> QCE/LB_PRIVATE(vip+vpcId)
	clbTargets, _, err := disc.Discover(context.Background(), "clb", "ap-guangzhou")
	if err != nil {
		t.Fatalf("Discover(clb): %v", err)
	}
	if len(clbTargets) != 2 || clbCalls.Load() != 1 {
		t.Fatalf("unexpected CLB targets: %+v", clbTargets)
	}
	if clbTargets[0].Namespace != "QCE/LB_PUBLIC" || clbTargets[0].Dimensions["loadBalancerId"] != "lb-pub-1" {
		t.Fatalf("unexpected public CLB target: %+v", clbTargets[0])
	}
	if clbTargets[1].Namespace != "QCE/LB_PRIVATE" || clbTargets[1].Dimensions["vip"] != "10.3.1.20" || clbTargets[1].Dimensions["vpcId"] != "vpc-abc123" {
		t.Fatalf("unexpected internal CLB target: %+v", clbTargets[1])
	}
}
