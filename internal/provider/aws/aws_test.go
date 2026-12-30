package aws

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func TestSigV4AndCloudWatchGetMetricDataAndELBDiscovery(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKIAEXAMPLE/") {
			t.Errorf("missing or invalid SigV4 header: %s", r.Header.Get("Authorization"))
		}
		_ = r.ParseForm()
		action := r.FormValue("Action")
		switch action {
		case "DescribeLoadBalancers":
			_, _ = w.Write([]byte(`<DescribeLoadBalancersResponse><DescribeLoadBalancersResult><LoadBalancers><member><LoadBalancerArn>arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/my-alb/1234567890abcdef</LoadBalancerArn><LoadBalancerName>my-alb</LoadBalancerName><Type>application</Type></member></LoadBalancers></DescribeLoadBalancersResult></DescribeLoadBalancersResponse>`))
		case "DescribeTargetGroups":
			_, _ = w.Write([]byte(`<DescribeTargetGroupsResponse><DescribeTargetGroupsResult><TargetGroups><member><TargetGroupArn>arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/api-tg/abcdef1234567890</TargetGroupArn><TargetGroupName>api-tg</TargetGroupName></member></TargetGroups></DescribeTargetGroupsResult></DescribeTargetGroupsResponse>`))
		case "GetMetricData":
			_, _ = w.Write([]byte(`<GetMetricDataResponse><GetMetricDataResult><MetricDataResults><member><Id>m1</Id><Timestamps><member>2026-12-30T04:00:00Z</member><member>2026-12-30T04:01:00Z</member></Timestamps><Values><member>12.5</member><member>19.75</member></Values></member></MetricDataResults></GetMetricDataResult></GetMetricDataResponse>`))
		default:
			http.Error(w, "unknown action: "+action, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	p, err := New(Config{
		AccessKeyID:     "AKIAEXAMPLE",
		SecretAccessKey: "SECRETEXAMPLE",
		CustomEndpoints: map[string]string{
			"elasticloadbalancing": srv.URL,
			"monitoring":           srv.URL,
		},
	})
	if err != nil {
		t.Fatalf("New aws provider: %v", err)
	}
	defer p.Close()

	targets, _, err := p.Discover(context.Background(), "elb", "us-east-1")
	if err != nil {
		t.Fatalf("Discover elb: %v", err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected 2 targets (1 LB + 1 TargetGroup), got %d: %+v", len(targets), targets)
	}
	if targets[0].Namespace != "AWS/ApplicationELB" || targets[0].Dimensions["LoadBalancer"] != "app/my-alb/1234567890abcdef" {
		t.Fatalf("unexpected LB target: %+v", targets[0])
	}
	if targets[1].Dimensions["TargetGroup"] != "targetgroup/api-tg/abcdef1234567890" {
		t.Fatalf("unexpected TargetGroup target: %+v", targets[1])
	}

	k := types.DimsKey(targets[0].Dimensions)
	res, reqs, err := p.FetchBatch(context.Background(), provider.BatchQueryParams{
		Region:     "us-east-1",
		Namespace:  "AWS/ApplicationELB",
		MetricName: "ActiveConnectionCount",
		Stat:       "Average",
		Period:     60,
		StartTime:  time.Now().Add(-5 * time.Minute),
		EndTime:    time.Now(),
		Items:      map[string]map[string]string{k: targets[0].Dimensions},
		Order:      []string{k},
	})
	if err != nil || reqs != 1 {
		t.Fatalf("FetchBatch failed: err=%v reqs=%d", err, reqs)
	}
	if pv, ok := res[k]; !ok || pv.Value != 19.75 {
		t.Fatalf("expected latest value 19.75, got %+v", res)
	}
}
