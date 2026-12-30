package naming

import "testing"

func TestMetricName(t *testing.T) {
	tests := []struct {
		ns     string
		metric string
		want   string
	}{
		{"QCE/CVM", "BaseCpuUsage", "qce_cvm_base_cpu_usage"},
		{"QCE/CVM", "CpuUsage", "qce_cvm_cpu_usage"},
		{"QCE/CDB", "CapacityRate", "qce_cdb_capacity_rate"},
		{"QCE/CDB", "Qps", "qce_cdb_qps"},
		{"QCE/REDIS_MEM", "CmdHitsRatio", "qce_redis_mem_cmd_hits_ratio"},
		{"QCE/LB_PUBLIC", "ClbHttp5xx", "qce_lb_public_clb_http5xx"},
		{"QCE/CKAFKA", "InstanceInTraffic", "qce_ckafka_instance_in_traffic"},
		{"QCE/CVM", "vm.TcpCount", "qce_cvm_vm_tcp_count"},
		{"", "CPUUsage", "cpu_usage"},
	}

	for _, tc := range tests {
		got := MetricName(tc.ns, tc.metric)
		if got != tc.want {
			t.Errorf("MetricName(%q, %q) = %q, want %q", tc.ns, tc.metric, got, tc.want)
		}
	}
}

func TestLabelKey(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"InstanceId", "instance_id"},
		{"loadBalancerId", "load_balancer_id"},
		{"unInstanceId", "un_instance_id"},
		{"vm_uuid", "vm_uuid"},
		{"123key", "l_123key"},
		{"", "unknown"},
	}
	for _, tc := range tests {
		got := LabelKey(tc.in)
		if got != tc.want {
			t.Errorf("LabelKey(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
