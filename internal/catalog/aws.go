package catalog

import (
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func init() {
	register(awsEC2Spec())
	register(awsRDSSpec())
	register(awsElastiCacheSpec())
	register(awsMSKSpec())
	register(awsELBSpec())
	register(awsCloudFrontSpec())
	register(awsLambdaSpec())
	register(awsGlobalAcceleratorSpec())
}

// awsEC2Spec defines built-in AWS/EC2 metrics (9 metrics).
func awsEC2Spec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "ec2",
		DefaultNamespace: "AWS/EC2",
		Metrics: []types.MetricSpec{
			{SourceName: "CPUUtilization", Suffix: "cpu_usage", Description: "CPU 使用率(%)", Stat: "Average"},
			{SourceName: "NetworkIn", Suffix: "network_in", Description: "网络入流量(bytes)", Stat: "Sum"},
			{SourceName: "NetworkOut", Suffix: "network_out", Description: "网络出流量(bytes)", Stat: "Sum"},
			{SourceName: "StatusCheckFailed", Suffix: "status_check_failed", Description: "状态检查失败数", Stat: "Maximum"},
			{SourceName: "StatusCheckFailed_Instance", Suffix: "instance_status_check_failed", Description: "实例状态检查失败数", Stat: "Maximum"},
			{SourceName: "StatusCheckFailed_System", Suffix: "system_status_check_failed", Description: "系统状态检查失败数", Stat: "Maximum"},
			{SourceName: "CPUCreditBalance", Suffix: "cpu_credit_balance", Description: "CPU 积分余额", Stat: "Average"},
			{SourceName: "InstanceEBSIOPSExceededCheck", Suffix: "ebs_iops_exceeded", Description: "实例 EBS IOPS 超限标记", Stat: "Maximum"},
			{SourceName: "InstanceEBSThroughputExceededCheck", Suffix: "ebs_throughput_exceeded", Description: "实例 EBS 吞吐超限标记", Stat: "Maximum"},
		},
	}
}

// awsRDSSpec defines built-in AWS/RDS metrics (17 metrics).
func awsRDSSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "rds",
		DefaultNamespace: "AWS/RDS",
		Metrics: []types.MetricSpec{
			{SourceName: "CPUUtilization", Suffix: "cpu_usage", Description: "CPU 使用率(%)", Stat: "Average"},
			{SourceName: "FreeableMemory", Suffix: "freeable_memory", Description: "可用内存(bytes)", Stat: "Average"},
			{SourceName: "SwapUsage", Suffix: "swap_usage", Description: "交换分区使用量(bytes)", Stat: "Average"},
			{SourceName: "DatabaseConnections", Suffix: "connections", Description: "数据库连接数", Stat: "Average"},
			{SourceName: "FreeStorageSpace", Suffix: "free_storage_space", Description: "可用存储空间(bytes)", Stat: "Average"},
			{SourceName: "ReadIOPS", Suffix: "read_iops", Description: "读 IOPS", Stat: "Average"},
			{SourceName: "WriteIOPS", Suffix: "write_iops", Description: "写 IOPS", Stat: "Average"},
			{SourceName: "ReadLatency", Suffix: "read_latency", Description: "磁盘读延迟(秒)", Stat: "Average"},
			{SourceName: "WriteLatency", Suffix: "write_latency", Description: "磁盘写延迟(秒)", Stat: "Average"},
			{SourceName: "DiskQueueDepth", Suffix: "disk_queue_depth", Description: "磁盘队列深度", Stat: "Average"},
			{SourceName: "ReplicaLag", Suffix: "replica_lag", Description: "只读副本延迟(秒)", Stat: "Average"},
			{SourceName: "DBLoad", Suffix: "db_load", Description: "数据库负载(AAS)", Stat: "Average"},
			{SourceName: "CPUCreditBalance", Suffix: "cpu_credit_balance", Description: "CPU 积分余额", Stat: "Average"},
			{SourceName: "DataVolumeIOPSExceededCheck", Suffix: "data_volume_iops_exceeded", Description: "数据卷 IOPS 超限标记", Stat: "Maximum"},
			{SourceName: "DataVolumeThroughputExceededCheck", Suffix: "data_volume_throughput_exceeded", Description: "数据卷吞吐超限标记", Stat: "Maximum"},
			{SourceName: "InstanceEBSIOPSExceededCheck", Suffix: "instance_ebs_iops_exceeded", Description: "实例 EBS IOPS 超限标记", Stat: "Maximum"},
			{SourceName: "InstanceEBSThroughputExceededCheck", Suffix: "instance_ebs_throughput_exceeded", Description: "实例 EBS 吞吐超限标记", Stat: "Maximum"},
		},
	}
}

// awsElastiCacheSpec defines built-in AWS/ElastiCache metrics (19 metrics).
func awsElastiCacheSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "elasticache",
		DefaultNamespace: "AWS/ElastiCache",
		Metrics: []types.MetricSpec{
			{SourceName: "CPUUtilization", Suffix: "cpu_usage", Description: "CPU 使用率(%)", Stat: "Average"},
			{SourceName: "EngineCPUUtilization", Suffix: "engine_cpu_usage", Description: "引擎 CPU 使用率(%)", Stat: "Average"},
			{SourceName: "FreeableMemory", Suffix: "freeable_memory", Description: "可用内存(bytes)", Stat: "Average"},
			{SourceName: "SwapUsage", Suffix: "swap_usage", Description: "交换分区使用量(bytes)", Stat: "Average"},
			{SourceName: "DatabaseMemoryUsagePercentage", Suffix: "memory_usage_percent", Description: "内存使用率(%)", Stat: "Average"},
			{SourceName: "DatabaseCapacityUsagePercentage", Suffix: "capacity_usage_percent", Description: "容量使用率(%)", Stat: "Average"},
			{SourceName: "CPUCreditBalance", Suffix: "cpu_credit_balance", Description: "CPU 积分余额", Stat: "Average"},
			{SourceName: "CurrConnections", Suffix: "connections", Description: "当前连接数", Stat: "Average"},
			{SourceName: "RejectedConnections", Suffix: "rejected_connections", Description: "被拒绝连接数", Stat: "Sum"},
			{SourceName: "BlockedConnections", Suffix: "blocked_connections", Description: "被阻塞连接数", Stat: "Sum"},
			{SourceName: "ErrorCount", Suffix: "error_count", Description: "执行错误数", Stat: "Sum"},
			{SourceName: "CacheHits", Suffix: "cache_hits", Description: "缓存命中数", Stat: "Sum"},
			{SourceName: "CacheMisses", Suffix: "cache_misses", Description: "缓存未命中数", Stat: "Sum"},
			{SourceName: "Evictions", Suffix: "evictions", Description: "驱逐 key 数", Stat: "Sum"},
			{SourceName: "ReplicationLag", Suffix: "replication_lag", Description: "主从复制延迟(秒)", Stat: "Average"},
			{SourceName: "NetworkBytesIn", Suffix: "network_in", Description: "网络入流量(bytes)", Stat: "Sum"},
			{SourceName: "NetworkBytesOut", Suffix: "network_out", Description: "网络出流量(bytes)", Stat: "Sum"},
			{SourceName: "NetworkBandwidthInAllowanceExceeded", Suffix: "network_in_allowance_exceeded", Description: "入方向带宽超限数", Stat: "Sum"},
			{SourceName: "NetworkBandwidthOutAllowanceExceeded", Suffix: "network_out_allowance_exceeded", Description: "出方向带宽超限数", Stat: "Sum"},
		},
	}
}

// awsMSKSpec defines built-in AWS/Kafka metrics (10 metrics).
func awsMSKSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "msk",
		DefaultNamespace: "AWS/Kafka",
		Metrics: []types.MetricSpec{
			{SourceName: "BytesInPerSec", Suffix: "bytes_in_per_sec", Description: "写入字节速率(bytes/s)", Stat: "Sum"},
			{SourceName: "BytesOutPerSec", Suffix: "bytes_out_per_sec", Description: "读取字节速率(bytes/s)", Stat: "Sum"},
			{SourceName: "MessagesInPerSec", Suffix: "messages_in_per_sec", Description: "写入消息速率(个/s)", Stat: "Sum"},
			{SourceName: "KafkaDataLogsDiskUsed", Suffix: "disk_used", Description: "数据日志磁盘使用量(bytes)", Stat: "Average"},
			{SourceName: "CpuUser", Suffix: "cpu_user", Description: "用户态 CPU(%)", Stat: "Average"},
			{SourceName: "CpuSystem", Suffix: "cpu_system", Description: "内核态 CPU(%)", Stat: "Average"},
			{SourceName: "ActiveControllerCount", Suffix: "active_controller_count", Description: "活跃控制器数", Stat: "Maximum"},
			{SourceName: "OfflinePartitionsCount", Suffix: "offline_partitions", Description: "离线分区数", Stat: "Maximum"},
			{SourceName: "UnderReplicatedPartitions", Suffix: "under_replicated_partitions", Description: "副本不足分区数", Stat: "Maximum"},
			{SourceName: "RequestHandlerAvgIdlePercent", Suffix: "request_handler_idle", Description: "请求处理空闲率", Stat: "Average"},
		},
	}
}

// awsELBSpec defines built-in AWS/ApplicationELB & AWS/NetworkELB metrics (23 metrics).
func awsELBSpec() *ServiceSpec {
	lbDims := []string{"LoadBalancer"}
	tgDims := []string{"LoadBalancer", "TargetGroup"}
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "elb",
		DefaultNamespace: "AWS/ApplicationELB",
		Metrics: []types.MetricSpec{
			{SourceName: "ActiveConnectionCount", Suffix: "active_connections", Description: "活跃连接数", Stat: "Average", RequiredDims: lbDims},
			{SourceName: "NewConnectionCount", Suffix: "new_connections", Description: "新建连接数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "ProcessedBytes", Suffix: "processed_bytes", Description: "处理字节数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "RequestCount", Suffix: "request_count", Description: "请求数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "HTTPCode_ELB_5XX_Count", Suffix: "elb_5xx_count", Description: "ELB 返回 5xx 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "HTTPCode_ELB_4XX_Count", Suffix: "elb_4xx_count", Description: "ELB 返回 4xx 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "HTTPCode_Target_5XX_Count", Suffix: "target_5xx_count", Description: "后端返回 5xx 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "HTTPCode_Target_4XX_Count", Suffix: "target_4xx_count", Description: "后端返回 4xx 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "TargetResponseTime", Suffix: "target_response_time", Description: "后端响应时间(秒)", Stat: "Average", RequiredDims: lbDims},
			{SourceName: "TargetConnectionErrorCount", Suffix: "target_connection_error_count", Description: "后端连接错误数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "ClientTLSNegotiationErrorCount", Suffix: "client_tls_negotiation_error_count", Description: "客户端 TLS 握手失败数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "CapacityUtilization", Suffix: "capacity_utilization", Description: "容量利用率(%)", Stat: "Average", RequiredDims: lbDims},
			{SourceName: "ConsumedLCUs", Suffix: "consumed_lcus", Description: "消耗 LCU 数", Stat: "Average", RequiredDims: lbDims},
			{SourceName: "ActiveFlowCount", Suffix: "active_flow_count", Description: "活跃流数", Stat: "Average", RequiredDims: lbDims},
			{SourceName: "NewFlowCount", Suffix: "new_flow_count", Description: "新建流数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "RejectedFlowCount", Suffix: "rejected_flow_count", Description: "被拒绝流数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "TCP_Client_Reset_Count", Suffix: "tcp_client_reset_count", Description: "客户端侧 TCP Reset 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "TCP_ELB_Reset_Count", Suffix: "tcp_elb_reset_count", Description: "NLB 侧 TCP Reset 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "TCP_Target_Reset_Count", Suffix: "tcp_target_reset_count", Description: "后端侧 TCP Reset 数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "PortAllocationErrorCount", Suffix: "port_allocation_error_count", Description: "端口分配错误数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "UnhealthyRoutingFlowCount", Suffix: "unhealthy_routing_flow_count", Description: "健康检查异常路由流数", Stat: "Sum", RequiredDims: lbDims},
			{SourceName: "HealthyHostCount", Suffix: "healthy_host_count", Description: "健康主机数", Stat: "Average", RequiredDims: tgDims},
			{SourceName: "UnHealthyHostCount", Suffix: "unhealthy_host_count", Description: "异常主机数", Stat: "Average", RequiredDims: tgDims},
		},
	}
}

// awsCloudFrontSpec defines built-in AWS/CloudFront metrics (6 metrics, us-east-1, 300s/15m).
func awsCloudFrontSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "cloudfront",
		DefaultNamespace: "AWS/CloudFront",
		DefaultPeriod:    300,
		DefaultWindow:    15 * time.Minute,
		FixedRegions:     []string{"us-east-1"},
		Metrics: []types.MetricSpec{
			{SourceName: "Requests", Suffix: "requests", Description: "请求数", Stat: "Sum"},
			{SourceName: "BytesDownloaded", Suffix: "bytes_downloaded", Description: "下载字节数", Stat: "Sum"},
			{SourceName: "BytesUploaded", Suffix: "bytes_uploaded", Description: "上传字节数", Stat: "Sum"},
			{SourceName: "4xxErrorRate", Suffix: "4xx_error_rate", Description: "4xx 错误率(%)", Stat: "Average"},
			{SourceName: "5xxErrorRate", Suffix: "5xx_error_rate", Description: "5xx 错误率(%)", Stat: "Average"},
			{SourceName: "TotalErrorRate", Suffix: "total_error_rate", Description: "总错误率(%)", Stat: "Average"},
		},
	}
}

// awsLambdaSpec defines built-in AWS/Lambda metrics (8 metrics).
func awsLambdaSpec() *ServiceSpec {
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "lambda",
		DefaultNamespace: "AWS/Lambda",
		Metrics: []types.MetricSpec{
			{SourceName: "Invocations", Suffix: "invocations", Description: "调用次数", Stat: "Sum"},
			{SourceName: "Errors", Suffix: "errors", Description: "错误数", Stat: "Sum"},
			{SourceName: "Throttles", Suffix: "throttles", Description: "限流次数", Stat: "Sum"},
			{SourceName: "Duration", Suffix: "duration", Description: "执行耗时(ms)", Stat: "Average"},
			{SourceName: "ConcurrentExecutions", Suffix: "concurrent_executions", Description: "并发执行数", Stat: "Maximum"},
			{SourceName: "AsyncEventsReceived", Suffix: "async_events_received", Description: "异步事件接收数", Stat: "Sum"},
			{SourceName: "AsyncEventsDropped", Suffix: "async_events_dropped", Description: "异步事件丢弃数", Stat: "Sum"},
			{SourceName: "AsyncEventAge", Suffix: "async_event_age", Description: "异步事件积压时长(ms)", Stat: "Maximum"},
		},
	}
}

// awsGlobalAcceleratorSpec defines built-in AWS/GlobalAccelerator metrics (10 metrics, us-west-2).
func awsGlobalAcceleratorSpec() *ServiceSpec {
	listenerDims := []string{"Accelerator", "Listener"}
	egDims := []string{"Accelerator", "Listener", "EndpointGroup"}
	return &ServiceSpec{
		Cloud:            "aws",
		Service:          "globalaccelerator",
		DefaultNamespace: "AWS/GlobalAccelerator",
		FixedRegions:     []string{"us-west-2"},
		Metrics: []types.MetricSpec{
			{SourceName: "ActiveFlowCount", Suffix: "active_flow_count", Description: "活跃流数", Stat: "Average", RequiredDims: listenerDims},
			{SourceName: "NewFlowCount", Suffix: "new_flow_count", Description: "新建流数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "ProcessedBytesIn", Suffix: "processed_bytes_in", Description: "入方向处理字节数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "ProcessedBytesOut", Suffix: "processed_bytes_out", Description: "出方向处理字节数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "PacketsProcessed", Suffix: "packets_processed", Description: "处理数据包数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "TCP_Client_Reset_Count", Suffix: "tcp_client_reset_count", Description: "客户端侧 TCP Reset 数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "TCP_Endpoint_Reset_Count", Suffix: "tcp_endpoint_reset_count", Description: "端点侧 TCP Reset 数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "TCP_AGA_Reset_Count", Suffix: "tcp_aga_reset_count", Description: "加速器侧 TCP Reset 数", Stat: "Sum", RequiredDims: listenerDims},
			{SourceName: "HealthyEndpointCount", Suffix: "healthy_endpoint_count", Description: "健康端点数", Stat: "Average", RequiredDims: egDims},
			{SourceName: "UnhealthyEndpointCount", Suffix: "unhealthy_endpoint_count", Description: "异常端点数", Stat: "Average", RequiredDims: egDims},
		},
	}
}
