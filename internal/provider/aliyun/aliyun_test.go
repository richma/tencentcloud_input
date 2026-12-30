package aliyun

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func TestBuildSignedFormAndCMSFetchBatch(t *testing.T) {
	form, err := BuildSignedForm(SignParams{
		Method:    http.MethodPost,
		Action:    "DescribeMetricLast",
		Version:   "2019-01-01",
		Params:    map[string]string{"Namespace": "acs_ecs_dashboard", "MetricName": "CPUUtilization"},
		Creds:     Credentials{AccessKeyID: "AKIDTEST", AccessKeySecret: "SECRETTEST"},
		Timestamp: time.Unix(1700000000, 0).UTC(),
		Nonce:     "fixed-nonce",
	})
	if err != nil {
		t.Fatalf("BuildSignedForm: %v", err)
	}
	if !strings.Contains(form, "SignatureMethod=HMAC-SHA1") || !strings.Contains(form, "&Signature=") {
		t.Fatalf("unexpected signed form: %s", form)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
			return
		}
		action := r.FormValue("Action")
		switch action {
		case "DescribeInstances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalCount": 1,
				"Instances": map[string]any{
					"Instance": []map[string]any{
						{"InstanceId": "i-ecs001", "InstanceName": "web-01", "ZoneId": "cn-hangzhou-h"},
					},
				},
			})
		case "DescribeDBClusters":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalCount": 1,
				"DBClusters": map[string]any{
					"DBCluster": []map[string]any{
						{"DBClusterId": "cc-ck001", "DBClusterDescription": "ck-prod"},
					},
				},
			})
		case "DescribeMetricLast":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":       "200",
				"Datapoints": `[{"timestamp":1767050000000,"instanceId":"i-ecs001","Average":25.5},{"timestamp":1767050060000,"instanceId":"i-ecs001","Average":42.75}]`,
			})
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	p, err := New(Config{
		AccessKeyID:     "AKIDTEST",
		AccessKeySecret: "SECRETTEST",
		CustomEndpoints: map[string]string{
			"ecs":        srv.URL,
			"clickhouse": srv.URL,
			"cms":        srv.URL,
		},
	})
	if err != nil {
		t.Fatalf("New aliyun provider: %v", err)
	}
	defer p.Close()

	ecsTargets, _, err := p.Discover(context.Background(), "ecs", "cn-hangzhou")
	if err != nil || len(ecsTargets) != 1 || ecsTargets[0].Dimensions["instanceId"] != "i-ecs001" {
		t.Fatalf("Discover ecs failed: err=%v targets=%+v", err, ecsTargets)
	}
	ckTargets, _, err := p.Discover(context.Background(), "clickhouse", "cn-hangzhou")
	if err != nil || len(ckTargets) != 1 || ckTargets[0].Dimensions["logic_name"] != "cc-ck001" {
		t.Fatalf("Discover clickhouse failed: err=%v targets=%+v", err, ckTargets)
	}

	k := types.DimsKey(ecsTargets[0].Dimensions)
	res, reqs, err := p.FetchBatch(context.Background(), provider.BatchQueryParams{
		Region:     "cn-hangzhou",
		Namespace:  "acs_ecs_dashboard",
		MetricName: "CPUUtilization",
		Period:     60,
		Items:      map[string]map[string]string{k: ecsTargets[0].Dimensions},
		Order:      []string{k},
	})
	if err != nil || reqs != 1 {
		t.Fatalf("FetchBatch failed: err=%v reqs=%d", err, reqs)
	}
	if pv, ok := res[k]; !ok || pv.Value != 42.75 {
		t.Fatalf("expected newest value 42.75, got %+v", res)
	}
}
