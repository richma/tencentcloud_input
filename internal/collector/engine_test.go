package collector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/aliyun"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/aws"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/provider/tencent"
	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func TestEndToEndMultiCloudCollection(t *testing.T) {
	// 1. Tencent Cloud end-to-end (CDB discovery + GetMonitorData)
	tcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("X-TC-Action") {
		case "DescribeDBInstances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"TotalCount": 1,
					"Items": []map[string]any{
						{"InstanceId": "cdb-001", "InstanceName": "mysql-main", "InstanceType": 1, "Status": 1},
					},
				},
			})
		case "GetMonitorData":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": map[string]any{
					"Period": 60,
					"DataPoints": []map[string]any{
						{
							"Dimensions": []map[string]string{{"Name": "InstanceId", "Value": "cdb-001"}, {"Name": "InstanceType", "Value": "1"}},
							"Timestamps": []int64{1767050060},
							"Values":     []float64{77.5},
						},
					},
				},
			})
		}
	}))
	defer tcSrv.Close()

	tcProv, err := tencent.New(tencent.Config{
		SecretID:        "AK",
		SecretKey:       "SK",
		DefaultRegion:   "ap-guangzhou",
		CustomEndpoints: map[string]string{"cdb": tcSrv.URL, "monitor": tcSrv.URL},
	})
	if err != nil {
		t.Fatalf("tencent.New: %v", err)
	}
	tcEngine, err := NewEngine(EngineConfig{
		Cloud:      "tencent",
		Account:    "tc-prod",
		Regions:    []string{"ap-guangzhou"},
		BaseLabels: map[string]string{"product": "demo"},
		Provider:   tcProv,
		Services: []*ServicePlan{
			{Service: "cdb", Metrics: []string{"VolumeRate"}},
		},
	})
	if err != nil {
		t.Fatalf("NewEngine tencent: %v", err)
	}
	defer tcEngine.Close()

	var tcSamples []types.Sample
	tcEngine.Collect(context.Background(), time.Now(), func(s types.Sample) {
		tcSamples = append(tcSamples, s)
	})
	assertSample(t, tcSamples, "cloud_tencent_cdb_disk_usage_rate", 77.5, map[string]string{
		"cloud": "tencent", "account": "tc-prod", "region": "ap-guangzhou",
		"instance_id": "cdb-001", "instance_name": "mysql-main", "product": "demo",
	})

	// 2. Aliyun end-to-end (RDS discovery + DescribeMetricLast)
	aliSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.FormValue("Action") {
		case "DescribeDBInstances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"TotalRecordCount": 1,
				"Items": map[string]any{
					"DBInstance": []map[string]any{
						{"DBInstanceId": "rm-001", "DBInstanceDescription": "ali-mysql"},
					},
				},
			})
		case "DescribeMetricLast":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Code":       "200",
				"Datapoints": `[{"timestamp":1767050060000,"instanceId":"rm-001","Average":63.2}]`,
			})
		}
	}))
	defer aliSrv.Close()

	aliProv, err := aliyun.New(aliyun.Config{
		AccessKeyID:     "AK",
		AccessKeySecret: "SK",
		CustomEndpoints: map[string]string{"rds": aliSrv.URL, "cms": aliSrv.URL},
	})
	if err != nil {
		t.Fatalf("aliyun.New: %v", err)
	}
	aliEngine, err := NewEngine(EngineConfig{
		Cloud:    "aliyun",
		Account:  "ali-prod",
		Regions:  []string{"cn-hangzhou"},
		Provider: aliProv,
		Services: []*ServicePlan{
			{Service: "rds", Metrics: []string{"DiskUsage"}},
		},
	})
	if err != nil {
		t.Fatalf("NewEngine aliyun: %v", err)
	}
	defer aliEngine.Close()

	var aliSamples []types.Sample
	aliEngine.Collect(context.Background(), time.Now(), func(s types.Sample) {
		aliSamples = append(aliSamples, s)
	})
	assertSample(t, aliSamples, "cloud_aliyun_rds_disk_usage", 63.2, map[string]string{
		"cloud": "aliyun", "account": "ali-prod", "region": "cn-hangzhou",
		"instance_id": "rm-001", "instance_name": "ali-mysql",
	})

	// 3. AWS end-to-end (ELB + TargetGroup 4-tuple dimension split + GetMetricData)
	awsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.FormValue("Action") {
		case "DescribeLoadBalancers":
			_, _ = w.Write([]byte(`<DescribeLoadBalancersResponse><DescribeLoadBalancersResult><LoadBalancers><member><LoadBalancerArn>arn:aws:elasticloadbalancing:us-east-1:111:loadbalancer/app/web/abc</LoadBalancerArn><LoadBalancerName>web</LoadBalancerName><Type>application</Type></member></LoadBalancers></DescribeLoadBalancersResult></DescribeLoadBalancersResponse>`))
		case "DescribeTargetGroups":
			_, _ = w.Write([]byte(`<DescribeTargetGroupsResponse><DescribeTargetGroupsResult><TargetGroups><member><TargetGroupArn>arn:aws:elasticloadbalancing:us-east-1:111:targetgroup/api/def</TargetGroupArn><TargetGroupName>api</TargetGroupName></member></TargetGroups></DescribeTargetGroupsResult></DescribeTargetGroupsResponse>`))
		case "GetMetricData":
			_, _ = w.Write([]byte(`<GetMetricDataResponse><GetMetricDataResult><MetricDataResults><member><Id>m1</Id><Timestamps><member>2026-12-30T04:01:00Z</member></Timestamps><Values><member>4</member></Values></member></MetricDataResults></GetMetricDataResult></GetMetricDataResponse>`))
		}
	}))
	defer awsSrv.Close()

	awsProv, err := aws.New(aws.Config{
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		CustomEndpoints: map[string]string{"elasticloadbalancing": awsSrv.URL, "monitoring": awsSrv.URL},
	})
	if err != nil {
		t.Fatalf("aws.New: %v", err)
	}
	awsEngine, err := NewEngine(EngineConfig{
		Cloud:    "aws",
		Account:  "aws-prod",
		Regions:  []string{"us-east-1"},
		Provider: awsProv,
		Services: []*ServicePlan{
			{Service: "elb", Metrics: []string{"HealthyHostCount"}},
		},
	})
	if err != nil {
		t.Fatalf("NewEngine aws: %v", err)
	}
	defer awsEngine.Close()

	var awsSamples []types.Sample
	awsEngine.Collect(context.Background(), time.Now(), func(s types.Sample) {
		awsSamples = append(awsSamples, s)
	})
	assertSample(t, awsSamples, "cloud_aws_elb_healthy_host_count", 4, map[string]string{
		"cloud": "aws", "account": "aws-prod", "region": "us-east-1",
		"instance_id": "targetgroup/api/def", "instance_name": "web/api",
	})
}

func assertSample(t *testing.T, samples []types.Sample, name string, wantVal float64, wantLabels map[string]string) {
	t.Helper()
	for _, s := range samples {
		if s.Name != name {
			continue
		}
		if s.Value != wantVal {
			t.Fatalf("metric %s value = %v, want %v", name, s.Value, wantVal)
		}
		for k, v := range wantLabels {
			if s.Labels[k] != v {
				t.Fatalf("metric %s label %q = %q, want %q (all=%v)", name, k, s.Labels[k], v, s.Labels)
			}
		}
		return
	}
	t.Fatalf("expected metric %q not found in %d samples", name, len(samples))
}
