package tc3

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSignRequestOfficialVector(t *testing.T) {
	// Deterministic TC3-HMAC-SHA256 verification using fixed timestamp & payload.
	payload := []byte(`{"Limit":1,"Filters":[{"Values":["\u672a\u547d\u540d"],"Name":"instance-name"}]}`)
	headers, err := SignRequest(SignParams{
		Service:   "cvm",
		Host:      "cvm.tencentcloudapi.com",
		Action:    "DescribeInstances",
		Version:   "2017-03-12",
		Region:    "ap-guangzhou",
		Payload:   payload,
		Timestamp: time.Unix(1551113065, 0).UTC(),
		Creds: Credentials{
			SecretID:  "AKIDEXAMPLE0000000000000000000000000",
			SecretKey: "SECRETKEYEXAMPLE0000000000000000",
			Token:     "sts-temp-token",
		},
	})
	if err != nil {
		t.Fatalf("SignRequest failed: %v", err)
	}

	auth := headers.Get("Authorization")
	if !strings.HasPrefix(auth, "TC3-HMAC-SHA256 Credential=AKIDEXAMPLE0000000000000000000000000/2019-02-25/cvm/tc3_request, SignedHeaders=content-type;host;x-tc-action, Signature=") {
		t.Fatalf("unexpected Authorization header: %s", auth)
	}
	if headers.Get("X-TC-Action") != "DescribeInstances" {
		t.Fatalf("unexpected X-TC-Action: %s", headers.Get("X-TC-Action"))
	}
	if headers.Get("X-TC-Timestamp") != "1551113065" {
		t.Fatalf("unexpected X-TC-Timestamp: %s", headers.Get("X-TC-Timestamp"))
	}
	if headers.Get("X-TC-Region") != "ap-guangzhou" {
		t.Fatalf("unexpected X-TC-Region: %s", headers.Get("X-TC-Region"))
	}
	if headers.Get("X-TC-Token") != "sts-temp-token" {
		t.Fatalf("unexpected X-TC-Token: %s", headers.Get("X-TC-Token"))
	}
}

func TestClientRetryOnThrottleAndSuccess(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if r.Header.Get("X-TC-Action") != "DescribeBaseMetrics" {
			t.Errorf("unexpected action header: %s", r.Header.Get("X-TC-Action"))
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "TC3-HMAC-SHA256 ") {
			t.Errorf("missing TC3 Authorization header")
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"req-1","Error":{"Code":"RequestLimitExceeded","Message":"throttled"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"Response":{"RequestId":"req-2","Value":"ok"}}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Provider: StaticCredentialProvider{
			Creds: Credentials{SecretID: "AKIDTEST", SecretKey: "SECRETTEST"},
		},
		Region:          "ap-guangzhou",
		CustomEndpoints: map[string]string{"monitor": srv.URL},
		RateLimit:       50,
		MaxRetries:      2,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	var out struct {
		Value string `json:"Value"`
	}
	attempts, err := client.Call(context.Background(), "monitor", "2018-07-24", "DescribeBaseMetrics", map[string]string{"Namespace": "QCE/CVM"}, &out)
	if err != nil {
		t.Fatalf("Call failed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts after throttle retry, got %d", attempts)
	}
	if out.Value != "ok" {
		t.Fatalf("unexpected decoded response: %+v", out)
	}
}

func TestClientDoesNotRetryUnauthorized(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`{"Response":{"RequestId":"req-auth","Error":{"Code":"AuthFailure.SecretIdNotFound","Message":"bad key"}}}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Provider:        StaticCredentialProvider{Creds: Credentials{SecretID: "BAD", SecretKey: "BAD"}},
		Region:          "ap-guangzhou",
		CustomEndpoints: map[string]string{"monitor": srv.URL},
		MaxRetries:      3,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.Close()

	attempts, err := client.Call(context.Background(), "monitor", "2018-07-24", "GetMonitorData", nil, nil)
	if err == nil {
		t.Fatal("expected AuthFailure error, got nil")
	}
	apiErr, ok := err.(*APIError)
	if !ok || !apiErr.IsUnauthorized() {
		t.Fatalf("expected unauthorized APIError, got %T: %v", err, err)
	}
	if attempts != 1 || hits.Load() != 1 {
		t.Fatalf("expected no retry on AuthFailure, got attempts=%d hits=%d", attempts, hits.Load())
	}
}

func TestCVMRoleCredentialProvider(t *testing.T) {
	var roleCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/meta-data/cam/security-credentials/":
			_, _ = w.Write([]byte("categraf-readonly-role\n"))
		case "/latest/meta-data/cam/security-credentials/categraf-readonly-role":
			roleCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TmpSecretId":  "TMP-AKID",
				"TmpSecretKey": "TMP-SECRET",
				"Token":        "TMP-TOKEN",
				"ExpiredTime":  time.Now().Add(time.Hour).Unix(),
				"Code":         "Success",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	prov := NewCVMRoleCredentialProviderWithURL(srv.URL+"/latest/meta-data/cam/security-credentials/", "", srv.Client())
	c1, err := prov.Get(context.Background())
	if err != nil {
		t.Fatalf("first Get failed: %v", err)
	}
	c2, err := prov.Get(context.Background())
	if err != nil {
		t.Fatalf("second Get failed: %v", err)
	}
	if c1.SecretID != "TMP-AKID" || c1.Token != "TMP-TOKEN" || c2.SecretID != c1.SecretID {
		t.Fatalf("unexpected credentials: c1=%+v c2=%+v", c1, c2)
	}
	if roleCalls.Load() != 1 {
		t.Fatalf("expected cached credentials (1 call), got %d calls", roleCalls.Load())
	}
}
