package catalog

import (
	"testing"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/naming"
)

func TestAllCloudsCatalogCounts(t *testing.T) {
	expected := map[string]map[string]int{
		"tencent": {
			"cvm":    21,
			"cdb":    66,
			"redis":  35,
			"clb":    50,
			"ckafka": 37,
		},
		"aliyun": {
			"ecs":        11,
			"rds":        15,
			"redis":      12,
			"kafka":      12,
			"clickhouse": 10,
			"slb":        5,
		},
		"aws": {
			"ec2":               9,
			"rds":               17,
			"elasticache":       19,
			"msk":               10,
			"elb":               23,
			"cloudfront":        6,
			"lambda":            8,
			"globalaccelerator": 10,
		},
	}

	total := 0
	for cloud, services := range expected {
		for svc, want := range services {
			spec, err := Get(cloud, svc)
			if err != nil {
				t.Fatalf("Get(%q, %q) failed: %v", cloud, svc, err)
			}
			if len(spec.Metrics) != want {
				t.Errorf("%s/%s metric count = %d, want %d", cloud, svc, len(spec.Metrics), want)
			}
			total += len(spec.Metrics)
		}
	}
	if total != 376 {
		t.Fatalf("total catalog metrics = %d, want 376", total)
	}
}

func TestGlobalServicesAndDimensionFilters(t *testing.T) {
	cf, err := Get("aws", "cloudfront")
	if err != nil {
		t.Fatalf("Get aws/cloudfront: %v", err)
	}
	if cf.DefaultPeriod != 300 || len(cf.FixedRegions) != 1 || cf.FixedRegions[0] != "us-east-1" {
		t.Fatalf("unexpected cloudfront defaults: %+v", cf)
	}

	ga, err := Get("aws", "globalaccelerator")
	if err != nil {
		t.Fatalf("Get aws/globalaccelerator: %v", err)
	}
	if len(ga.FixedRegions) != 1 || ga.FixedRegions[0] != "us-west-2" {
		t.Fatalf("unexpected globalaccelerator defaults: %+v", ga)
	}

	elb, _ := Get("aws", "elb")
	healthy, ok := elb.Lookup("HealthyHostCount")
	if !ok {
		t.Fatal("missing HealthyHostCount")
	}
	if healthy.SupportsDims(map[string]string{"LoadBalancer": "app/lb/1"}) {
		t.Fatal("HealthyHostCount must not match LB-only dimensions")
	}
	if !healthy.SupportsDims(map[string]string{"LoadBalancer": "app/lb/1", "TargetGroup": "targetgroup/tg/1"}) {
		t.Fatal("HealthyHostCount must match LoadBalancer+TargetGroup dimensions")
	}

	cvm, _ := Get("tencent", "cvm")
	selected := cvm.SelectMetrics([]string{"Outratio", "CustomMetric"}, map[string]string{"CustomMetric": "custom_metric"}, naming.SnakeCase)
	if len(selected) != 2 || selected[0].Suffix != "wan_out_bandwidth_ratio" || selected[1].Suffix != "custom_metric" {
		t.Fatalf("unexpected selection: %+v", selected)
	}
}
