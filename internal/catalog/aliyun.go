package catalog

import "flashcat.cloud/categraf/inputs/tencentcloud/internal/types"

func init() {
	register(aliyunECSSpec())
	register(aliyunRDSSpec())
	register(aliyunRedisSpec())
	register(aliyunKafkaSpec())
	register(aliyunClickHouseSpec())
	register(aliyunSLBSpec())
}

// aliyunECSSpec defines built-in acs_ecs_dashboard metrics (11 metrics).
func aliyunECSSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "ecs",
		DefaultNamespace: "acs_ecs_dashboard",
		Metrics: []types.MetricSpec{
			{SourceName: "CPUUtilization", Suffix: "cpu_usage", Description: "CPU 使用率(%)"},
			{SourceName: "InternetInRate", Suffix: "internet_in_rate", Description: "公网入带宽(bps)"},
			{SourceName: "InternetOutRate", Suffix: "internet_out_rate", Description: "公网出带宽(bps)"},
			{SourceName: "IntranetInRate", Suffix: "intranet_in_rate", Description: "内网入带宽(bps)"},
			{SourceName: "IntranetOutRate", Suffix: "intranet_out_rate", Description: "内网出带宽(bps)"},
			{SourceName: "DiskReadIOPS", Suffix: "disk_read_iops", Description: "磁盘读 IOPS"},
			{SourceName: "DiskWriteIOPS", Suffix: "disk_write_iops", Description: "磁盘写 IOPS"},
			{SourceName: "DiskReadBPS", Suffix: "disk_read_bps", Description: "磁盘读吞吐(bytes/s)"},
			{SourceName: "DiskWriteBPS", Suffix: "disk_write_bps", Description: "磁盘写吞吐(bytes/s)"},
			{SourceName: "memory_usedutilization", Suffix: "memory_usage", Description: "内存使用率(%)"},
			{SourceName: "diskusage_utilization", Suffix: "disk_usage", Description: "磁盘使用率(%)"},
		},
	}
}

// aliyunRDSSpec defines built-in acs_rds_dashboard metrics (15 metrics).
func aliyunRDSSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "rds",
		DefaultNamespace: "acs_rds_dashboard",
		Metrics: []types.MetricSpec{
			{SourceName: "CpuUsage", Suffix: "cpu_usage", Description: "CPU 使用率(%)"},
			{SourceName: "MemoryUsage", Suffix: "memory_usage", Description: "内存使用率(%)"},
			{SourceName: "DiskUsage", Suffix: "disk_usage", Description: "磁盘使用率(%)"},
			{SourceName: "ConnectionUsage", Suffix: "connection_usage", Description: "连接数使用率(%)"},
			{SourceName: "IOPSUsage", Suffix: "iops_usage", Description: "IOPS 使用率(%)"},
			{SourceName: "DataDelay", Suffix: "replication_delay", Description: "主备延迟(秒)"},
			{SourceName: "MySQL_ActiveSessions", Suffix: "active_sessions", Description: "活跃会话数"},
			{SourceName: "MySQL_IbufReadHit", Suffix: "ibuf_read_hit", Description: "缓冲池读命中率(%)"},
			{SourceName: "MySQL_IOPS", Suffix: "iops", Description: "IOPS"},
			{SourceName: "MySQL_DataIOBytesPS", Suffix: "data_io_bytes_ps", Description: "数据 IO 吞吐(bytes/s)"},
			{SourceName: "MySQL_ComSelect", Suffix: "com_select", Description: "SELECT 次数"},
			{SourceName: "MySQL_ComInsert", Suffix: "com_insert", Description: "INSERT 次数"},
			{SourceName: "MySQL_ComUpdate", Suffix: "com_update", Description: "UPDATE 次数"},
			{SourceName: "MySQL_ComDelete", Suffix: "com_delete", Description: "DELETE 次数"},
			{SourceName: "MySQL_InnoDBRowLockTimePs", Suffix: "row_lock_time", Description: "行锁等待时间"},
		},
	}
}

// aliyunRedisSpec defines built-in acs_kvstore metrics (12 metrics).
func aliyunRedisSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "redis",
		DefaultNamespace: "acs_kvstore",
		Metrics: []types.MetricSpec{
			{SourceName: "CpuUsage", Suffix: "cpu_usage", Description: "CPU 使用率(%)"},
			{SourceName: "MemoryUsage", Suffix: "memory_usage", Description: "内存使用率(%)"},
			{SourceName: "UsedMemory", Suffix: "memory_used", Description: "已用内存(MB)"},
			{SourceName: "ConnectionUsage", Suffix: "connection_usage", Description: "连接使用率(%)"},
			{SourceName: "ConnCount", Suffix: "connections", Description: "连接数"},
			{SourceName: "TotalQps", Suffix: "qps", Description: "QPS"},
			{SourceName: "IntranetIn", Suffix: "in_flow", Description: "入方向流量(bytes/s)"},
			{SourceName: "IntranetOut", Suffix: "out_flow", Description: "出方向流量(bytes/s)"},
			{SourceName: "HitRate", Suffix: "hit_rate", Description: "命中率(%)"},
			{SourceName: "EvictedKeys", Suffix: "evicted_keys", Description: "驱逐 key 数"},
			{SourceName: "ExpiredKeys", Suffix: "expired_keys", Description: "过期 key 数"},
			{SourceName: "FailedCount", Suffix: "failed_count", Description: "失败次数"},
		},
	}
}

// aliyunKafkaSpec defines built-in acs_kafka metrics (12 metrics).
func aliyunKafkaSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "kafka",
		DefaultNamespace: "acs_kafka",
		Metrics: []types.MetricSpec{
			{SourceName: "instance_disk_capacity", Suffix: "disk_usage", Description: "磁盘使用率(%)"},
			{SourceName: "instance_message_input", Suffix: "message_input", Description: "消息写入量(bytes/s)"},
			{SourceName: "instance_message_output", Suffix: "message_output", Description: "消息消费量(bytes/s)"},
			{SourceName: "InstanceCpuUsageV2", Suffix: "cpu_usage", Description: "CPU 使用率(%)"},
			{SourceName: "InstanceTotalConnection", Suffix: "connections", Description: "连接数"},
			{SourceName: "instance_message_num_input", Suffix: "message_num_input", Description: "消息写入条数"},
			{SourceName: "instance_message_num_output", Suffix: "message_num_output", Description: "消息消费条数"},
			{SourceName: "instance_reqs_input", Suffix: "reqs_input", Description: "写入请求数"},
			{SourceName: "instance_reqs_output", Suffix: "reqs_output", Description: "消费请求数"},
			{SourceName: "InstanceMessageInputRatioV2", Suffix: "message_input_ratio", Description: "写入流量水位(%)"},
			{SourceName: "InstanceMessageOutputRatioV2", Suffix: "message_output_ratio", Description: "消费流量水位(%)"},
			{SourceName: "PartitionInstanceRatioV2", Suffix: "partition_ratio", Description: "分区使用率(%)"},
		},
	}
}

// aliyunClickHouseSpec defines built-in acs_clickhouse metrics (10 metrics).
func aliyunClickHouseSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "clickhouse",
		DefaultNamespace: "acs_clickhouse",
		Metrics: []types.MetricSpec{
			{SourceName: "cpu_usage", Suffix: "cpu_usage", Description: "CPU 使用率(%)"},
			{SourceName: "mem_usage", Suffix: "mem_usage", Description: "内存使用率(%)"},
			{SourceName: "mem_usage_size", Suffix: "mem_used", Description: "内存使用量(MB)"},
			{SourceName: "disk_usage", Suffix: "disk_usage", Description: "磁盘使用率(%)"},
			{SourceName: "disk_usage_size", Suffix: "disk_used", Description: "磁盘使用量(GB)"},
			{SourceName: "conn_usage", Suffix: "conn_usage", Description: "连接使用率(%)"},
			{SourceName: "conn_usage_count", Suffix: "connections", Description: "连接数"},
			{SourceName: "qps", Suffix: "qps", Description: "QPS"},
			{SourceName: "insert_mb_ps", Suffix: "insert_mb_ps", Description: "写入吞吐(MB/s)"},
			{SourceName: "insert_rows_ps", Suffix: "insert_rows_ps", Description: "写入行数(行/s)"},
		},
	}
}

// aliyunSLBSpec defines built-in acs_slb_dashboard metrics (5 metrics).
func aliyunSLBSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aliyun",
		Service:          "slb",
		DefaultNamespace: "acs_slb_dashboard",
		Metrics: []types.MetricSpec{
			{SourceName: "InstanceActiveConnection", Suffix: "active_connections", Description: "活跃连接数"},
			{SourceName: "InstanceNewConnection", Suffix: "new_connections", Description: "新建连接数"},
			{SourceName: "InstanceTrafficRX", Suffix: "inbound_traffic_bps", Description: "入方向流量"},
			{SourceName: "InstanceTrafficTX", Suffix: "outbound_traffic_bps", Description: "出方向流量"},
			{SourceName: "InstanceQps", Suffix: "qps", Description: "每秒请求数"},
		},
	}
}
