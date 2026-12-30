package envdetect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDetectTencentHostWithRole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/meta-data/instance-id":
			_, _ = w.Write([]byte("ins-12345678"))
		case "/latest/meta-data/placement/region":
			_, _ = w.Write([]byte("ap-guangzhou"))
		case "/latest/meta-data/cam/security-credentials/":
			_, _ = w.Write([]byte("categraf-readonly-role\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d := &Detector{
		client:     srv.Client(),
		tencentURL: srv.URL,
	}
	info := d.Detect(context.Background())
	if info.Cloud != CloudTencent || info.Region != "ap-guangzhou" || !info.HasRole || info.RoleName != "categraf-readonly-role" {
		t.Fatalf("unexpected Tencent HostInfo: %+v", info)
	}
}

func TestDetectAWSHostIMDSv2(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/latest/api/token" {
			_, _ = w.Write([]byte("imds-v2-token"))
			return
		}
		if r.Header.Get("X-aws-ec2-metadata-token") != "imds-v2-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/latest/meta-data/instance-id":
			_, _ = w.Write([]byte("i-0123456789abcdef0"))
		case "/latest/meta-data/placement/region":
			_, _ = w.Write([]byte("us-east-1"))
		case "/latest/meta-data/iam/security-credentials/":
			_, _ = w.Write([]byte("ec2-monitor-readonly"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	d := &Detector{
		client: srv.Client(),
		awsURL: srv.URL,
	}
	info := d.Detect(context.Background())
	if info.Cloud != CloudAWS || info.Region != "us-east-1" || !info.HasRole || info.RoleName != "ec2-monitor-readonly" {
		t.Fatalf("unexpected AWS HostInfo: %+v", info)
	}
}

func TestDetectFallbackToDMI(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "sys_vendor")
	if err := os.WriteFile(tmp, []byte("Alibaba Cloud\n"), 0o644); err != nil {
		t.Fatalf("write temp dmi: %v", err)
	}
	d := &Detector{
		client:  &http.Client{Timeout: 200 * time.Millisecond},
		dmiPath: tmp,
	}
	info := d.Detect(context.Background())
	if info.Cloud != CloudAliyun {
		t.Fatalf("expected aliyun from DMI fallback, got %+v", info)
	}
}
