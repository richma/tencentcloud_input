package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/tc3"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func TestFetchBatchChunkingAndPositionalFallback(t *testing.T) {
	var apiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		var req getMonitorDataReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode req: %v", err)
			return
		}
		if len(req.Instances) > 10 {
			t.Errorf("batch exceeded configured size 10: %d", len(req.Instances))
		}
		dps := make([]map[string]any, 0, len(req.Instances))
		for idx, inst := range req.Instances {
			dp := map[string]any{
				"Timestamps": []int64{1767050000, 1767050060, 1767050120},
				"Values":     []any{41.2, 89.431, nil}, // nil tail must be ignored
			}
			// Omit Dimensions on first item to verify positional fallback matches lib/cloudmonitor.py
			if idx > 0 {
				dp["Dimensions"] = inst.Dimensions
			}
			dps = append(dps, dp)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Response": map[string]any{
				"Period":     req.Period,
				"MetricName": req.MetricName,
				"DataPoints": dps,
			},
		})
	}))
	defer srv.Close()

	tcClient, err := tc3.NewClient(tc3.ClientConfig{
		Provider:        tc3.StaticCredentialProvider{Creds: tc3.Credentials{SecretID: "AK", SecretKey: "SK"}},
		Region:          "ap-guangzhou",
		CustomEndpoints: map[string]string{"monitor": srv.URL},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer tcClient.Close()

	items := make(map[string]map[string]string, 25)
	order := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		dims := map[string]string{
			"InstanceId":   fmt.Sprintf("cdb-%03d", i),
			"InstanceType": "1",
		}
		k := types.DimsKey(dims)
		items[k] = dims
		order = append(order, k)
	}

	mon := New(tcClient)
	res, reqs, err := mon.FetchBatch(context.Background(), BatchQueryParams{
		Region:         "ap-guangzhou",
		Namespace:      "QCE/CDB",
		MetricName:     "VolumeRate",
		Period:         60,
		StartTime:      time.Unix(1767049820, 0),
		EndTime:        time.Unix(1767050120, 0),
		Items:          items,
		Order:          order,
		BatchSize:      10,
		FallbackSingle: true,
	})
	if err != nil {
		t.Fatalf("FetchBatch: %v", err)
	}
	if reqs != 3 || apiCalls.Load() != 3 {
		t.Fatalf("expected 3 batched API calls, got reqs=%d hits=%d", reqs, apiCalls.Load())
	}
	if len(res) != 25 {
		t.Fatalf("expected 25 matched series, got %d", len(res))
	}
	pv := res[order[0]]
	if pv.Value != 89.431 || pv.Timestamp.Unix() != 1767050060 {
		t.Fatalf("expected latest non-null 89.431 @ 1767050060, got %+v", pv)
	}
}

func TestFetchBatchFallbackToSingleOnError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req getMonitorDataReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if len(req.Instances) > 1 {
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"batch-err","Error":{"Code":"InvalidParameterValue","Message":"bad instance in batch"}}}`))
			return
		}
		// Single call succeeds for cdb-ok, fails for cdb-bad
		instID := req.Instances[0].Dimensions[0].Value
		if instID == "cdb-bad" {
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"single-err","Error":{"Code":"InvalidParameterValue","Message":"unsupported"}}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Response": map[string]any{
				"Period":     60,
				"MetricName": req.MetricName,
				"DataPoints": []map[string]any{
					{
						"Dimensions": req.Instances[0].Dimensions,
						"Timestamps": []int64{1767050060},
						"Values":     []float64{62.5},
					},
				},
			},
		})
	}))
	defer srv.Close()

	tcClient, _ := tc3.NewClient(tc3.ClientConfig{
		Provider:        tc3.StaticCredentialProvider{Creds: tc3.Credentials{SecretID: "AK", SecretKey: "SK"}},
		Region:          "ap-guangzhou",
		CustomEndpoints: map[string]string{"monitor": srv.URL},
	})
	defer tcClient.Close()

	d1 := map[string]string{"InstanceId": "cdb-ok"}
	d2 := map[string]string{"InstanceId": "cdb-bad"}
	k1, k2 := types.DimsKey(d1), types.DimsKey(d2)

	mon := New(tcClient)
	res, reqs, err := mon.FetchBatch(context.Background(), BatchQueryParams{
		Region:         "ap-guangzhou",
		Namespace:      "QCE/CDB",
		MetricName:     "CpuUseRate",
		Period:         60,
		StartTime:      time.Unix(1767049800, 0),
		EndTime:        time.Unix(1767050100, 0),
		Items:          map[string]map[string]string{k1: d1, k2: d2},
		Order:          []string{k1, k2},
		BatchSize:      10,
		FallbackSingle: true,
	})
	if err == nil {
		t.Fatal("expected partial error from cdb-bad to be surfaced")
	}
	if reqs != 3 {
		t.Fatalf("expected 1 failed batch + 2 single fallback calls = 3, got %d", reqs)
	}
	if pv, ok := res[k1]; !ok || pv.Value != 62.5 {
		t.Fatalf("expected healthy cdb-ok to succeed via fallback, got %+v", res)
	}
}
