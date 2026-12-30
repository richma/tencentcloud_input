# tencentcloud_input — 多云监控原生 Go Categraf 插件

面向生产环境多云监控与夜莺 V9（Nightingale V9）绘图/告警的统一原生 Go [`flashcatcloud/categraf`](https://github.com/flashcatcloud/categraf) 采集插件。

通过统一架构对接三大云厂商官方云监控 API：
- **腾讯云（`tencent`）**：`GetMonitorData`（原生 `TC3-HMAC-SHA256` 签名）
- **阿里云（`aliyun`）**：`DescribeMetricLast`（原生 RPC `HMAC-SHA1` 签名）
- **AWS（`aws`）**：CloudWatch `GetMetricData`（原生 `AWS4-HMAC-SHA256` SigV4 签名）

> **零第三方 SDK 依赖**：三大云厂商的请求签名、实例角色临时凭证自动刷新（CVM CAM / ECS RAM / EC2 IMDSv2）、资源自动发现与云监控批量拉取全部基于 Go 标准库实现，合入 Categraf 源码编译时**不新增任何 `go.mod` 外部依赖**。

---

## 1. 架构设计

采用**统一插件进程 + 云厂商驱动解耦 + 服务目录声明式注册**的分层架构，兼顾多云生产部署的简洁性与高可用隔离：

```mermaid
graph TD
    A["Categraf 主进程<br/>inputs/tencentcloud"] --> B["多账号/多云配置<br/>conf/input.tencentcloud/*.toml"]
    B --> C["统一采集引擎<br/>internal/collector/engine.go"]
    C --> D["声明式服务指标目录<br/>3 云厂商 × 19 服务 × 376 指标"]
    C --> E["腾讯云驱动<br/>TC3-HMAC-SHA256 + GetMonitorData"]
    C --> F["阿里云驱动<br/>RPC HMAC-SHA1 + DescribeMetricLast"]
    C --> G["AWS 驱动<br/>SigV4 + CloudWatch GetMetricData"]
    E --> H["资源自动发现与 TTL 缓存<br/>令牌桶限流 + 退避重试 + 单实例降级"]
    F --> H
    G --> H
    H --> I["统一指标与标签规范<br/>cloud_厂商_服务_指标名"]
    I --> J["Categraf SampleList<br/>Remote Write 上报夜莺 V9 / 时序库"]
```

### 核心特性
- **多云多账号强隔离**：每个 `[[instances]]` 块（或 `conf/input.tencentcloud/` 下的独立 `*.toml` 文件）对应一个云厂商账号，拥有独立的凭证、限流桶、HTTP/2 连接池与并发池，单账号/单地域/单实例故障互不阻塞。
- **云环境自动探测与配置编排（部署期 + 运行期双层自适应）**：
  - 部署期提供 [`scripts/auto_configure.sh`](scripts/auto_configure.sh)，自动探测宿主机所在云环境（CVM / ECS / EC2 / 自建机房）与可用云凭证，自动启用匹配云的 `*.toml` 并禁用未命中的模板（支持 `--dry-run` 与 `--enable`/`--disable` 人工覆写）；
  - 运行期内置 `internal/envdetect` 与 `auth_mode = "auto"` / `endpoint_mode = "auto"` / `auto_skip_unconfigured = true`，同云自动走 VPC 内网域名与实例角色（CVM CAM / ECS RAM / EC2 IMDSv2），跨云自动走公网域名与环境变量凭证，无凭证云静默跳过不阻断其他采集。
- **实例发现缓存与静态清单双模式**：服务 `targets` 留空时自动分页发现全部实例并缓存（默认 `15m`，控制面抖动时自动降级复用旧缓存）；填写 `targets` 时仅采集指定实例，同时支持通过 `namespace` + `custom_metrics` 扩展任意自定义云监控命名空间。
- **自身可观测性**：自动上报 `cloud_monitor_scrape_success`、`cloud_monitor_scrape_duration_seconds`、`cloud_monitor_scrape_instances`、`cloud_monitor_api_request_count`，便于在夜莺 V9 中配置采集器失活告警。

---

## 2. 支持的云厂商、服务与指标目录（共 19 服务 / 376 指标）

### 2.1 腾讯云（`cloud = "tencent"`，单批最多 50 实例）

| 服务 (`service`) | 默认 Namespace | 自动发现维度 | 内置指标数 |
| :--- | :--- | :--- | :---: |
| `cvm` | `QCE/CVM` | `InstanceId` | 21 |
| `cdb` | `QCE/CDB` | `InstanceId` + `InstanceType` | 66 |
| `redis` | `QCE/REDIS_MEM` | `instanceid` | 35 |
| `clb` | `QCE/LB_PUBLIC` / `QCE/LB_PRIVATE` | 公网 `loadBalancerId` / 内网 `vip` + `vpcId` | 50 |
| `ckafka` | `QCE/CKAFKA` | `instanceId` | 37 |

### 2.2 阿里云（`cloud = "aliyun"`，单批最多 50 实例）

| 服务 (`service`) | 默认 Namespace | 自动发现维度 | 内置指标数 |
| :--- | :--- | :--- | :---: |
| `ecs` | `acs_ecs_dashboard` | `instanceId` | 11 |
| `rds` | `acs_rds_dashboard` | `instanceId` | 15 |
| `redis` | `acs_kvstore` | `instanceId` | 12 |
| `kafka` | `acs_kafka` | `instanceId` | 12 |
| `clickhouse` | `acs_clickhouse` | `logic_name` | 10 |
| `slb` | `acs_slb_dashboard` | `instanceId` | 5 |

### 2.3 AWS（`cloud = "aws"`，单批最多 500 指标查询）

| 服务 (`service`) | 默认 Namespace | 自动发现维度 / 特殊说明 | 内置指标数 |
| :--- | :--- | :--- | :---: |
| `ec2` | `AWS/EC2` | `InstanceId` | 9 |
| `rds` | `AWS/RDS` | `DBInstanceIdentifier` | 17 |
| `elasticache` | `AWS/ElastiCache` | `CacheClusterId` | 19 |
| `msk` | `AWS/Kafka` | `Cluster Name` | 10 |
| `elb` | `AWS/ApplicationELB` / `AWS/NetworkELB` | 自动区分 `LoadBalancer` 级与 `LoadBalancer` + `TargetGroup` 级 | 23 |
| `cloudfront` | `AWS/CloudFront` | `DistributionId` + `Region=Global`（自动固定 `us-east-1`、300s 粒度 / 15m 窗口） | 6 |
| `lambda` | `AWS/Lambda` | `FunctionName` | 8 |
| `globalaccelerator` | `AWS/GlobalAccelerator` | 自动区分 `Accelerator` + `Listener` 级与 `EndpointGroup` 级（固定 `us-west-2`） | 10 |

---

## 3. 统一指标与标签规范

- **指标命名**：`cloud_<cloud>_<service>_<suffix>`
  - 示例：`cloud_tencent_cdb_disk_usage_rate`、`cloud_aliyun_rds_cpu_usage`、`cloud_aws_elb_healthy_host_count`
- **基础标签**：
  - `cloud`（`tencent` / `aliyun` / `aws`）
  - `account`（账号别名，用于多项目隔离）
  - `region`（资源所在地域）
  - `instance_id`（资源唯一标识）
  - `instance_name`（资源名称）
  - `labels` 中配置的业务静态标签（例如 `product = "my-product"`）
  - 开启 `enrich_extra_labels = true` 后，可自动附加 `private_ip`、`public_ip`、`port`、`zone`、`vpc_id`、`instance_role` 等扩展标签。

---

## 4. 目录结构

```text
tencentcloud_input/
├── cloud.go                                 # Categraf 原生插件适配器（inputs.Add("tencentcloud", ...)）
├── internal/
│   ├── catalog/                             # 3 云厂商 19 服务 376 项声明式指标目录 + 单测
│   │   ├── catalog.go
│   │   ├── tencent.go
│   │   ├── aliyun.go
│   │   ├── aws.go
│   │   └── catalog_test.go
│   ├── collector/                           # 统一多云多地域并发采集引擎 + 端到端单测
│   │   ├── engine.go
│   │   └── engine_test.go
│   ├── envdetect/                           # 云主机元数据与 DMI 环境自动探测 + 单测
│   │   ├── detect.go
│   │   └── detect_test.go
│   ├── provider/                            # 云厂商驱动抽象与纯 Go 标准库实现
│   │   ├── provider.go
│   │   ├── tencent/                         # 腾讯云驱动
│   │   ├── aliyun/                          # 阿里云驱动（RPC HMAC-SHA1 + ECS RAM 角色 + 6 服务发现 + CMS）
│   │   └── aws/                             # AWS 驱动（SigV4 + EC2 IMDSv2 角色 + 8 服务发现 + CloudWatch）
│   ├── tc3/                                 # 腾讯云 TC3-HMAC-SHA256 签名与 CVM CAM 角色客户端 + 单测
│   ├── discovery/                           # 腾讯云 5 服务发现与 TTL 缓存 + 单测
│   ├── monitor/                             # 腾讯云 GetMonitorData 批量查询客户端 + 单测
│   ├── ratelimit/                           # 公共平滑令牌桶限流与退避重试
│   ├── naming/                              # 指标与标签蛇形规范化 + 单测
│   └── types/                               # 核心数据结构
├── conf/input.tencentcloud/
│   ├── README.md                            # 多云配置拆分与按账号热启停说明
│   ├── 00_global.toml                       # 全局采集周期（interval = 60）
│   ├── 10_tencent.toml                      # 腾讯云采集配置（默认启用）
│   ├── 20_aliyun.toml.example               # 阿里云采集模板（复制为 .toml 启用）
│   └── 30_aws.toml.example                  # AWS 采集模板（复制为 .toml 启用）
├── dashboards/
│   └── n9e_cloud_monitor_overview.json      # 夜莺 V9 多云监控概览仪表盘
├── scripts/
│   ├── auto_configure.sh                    # 自动探测宿主云环境与凭证，按需启用/禁用多云配置模板
│   └── install_into_categraf.sh             # 一键集成至 Categraf 源码并注册 agent/metrics_agent.go
├── Makefile
└── go.mod
```

---

## 5. 测试、编译与部署

### 5.1 运行单元测试（零外部依赖，离线可跑）

```bash
make test-unit
```

### 5.2 集成至 Categraf 源码并自动适配多云配置

```bash
git clone https://github.com/flashcatcloud/categraf.git /opt/categraf-src

# 方式 A：安装并自动探测当前宿主机环境启用对应云模板
bash scripts/install_into_categraf.sh /opt/categraf-src --auto-configure

# 方式 B：先安装，再单独预览并应用多云启停计划
make install CATEGRAF_DIR=/opt/categraf-src
bash scripts/auto_configure.sh --conf-dir /opt/categraf-src/conf/input.tencentcloud --dry-run
bash scripts/auto_configure.sh --conf-dir /opt/categraf-src/conf/input.tencentcloud

cd /opt/categraf-src
go test -race -v ./inputs/tencentcloud/...
go build -o categraf .
```

### 5.3 本地调试与夜莺 V9 接入

```bash
export TC_SECRET_ID="your-secret-id"
export TC_SECRET_KEY="your-secret-key"

./categraf --inputs tencentcloud --test --debug
```

验证输出正常后，将配置部署到 `/opt/categraf/conf/input.tencentcloud/`（保持 `00_global.toml` 置顶，按云厂商/账号分别维护 `10_tencent.toml`、`20_aliyun.toml`、`30_aws.toml`），重载 Categraf 并在夜莺 V9 导入 [`dashboards/n9e_cloud_monitor_overview.json`](dashboards/n9e_cloud_monitor_overview.json) 即可实时绘图与配置告警。

---

## 6. 最小只读权限建议

- **腾讯云 CAM**：`monitor:GetMonitorData`、`cvm:DescribeInstances`、`cdb:DescribeDBInstances`、`redis:DescribeInstances`、`clb:DescribeLoadBalancers`、`ckafka:DescribeInstances`
- **阿里云 RAM**：`AliyunCloudMonitorReadOnlyAccess` + `ecs:DescribeInstances`、`rds:DescribeDBInstances`、`kvstore:DescribeInstances`、`alikafka:GetInstanceList`、`clickhouse:DescribeDBClusters`、`slb:DescribeLoadBalancers`
- **AWS IAM**：`cloudwatch:GetMetricData` + `ec2:DescribeInstances`、`rds:DescribeDBInstances`、`elasticache:DescribeCacheClusters`、`kafka:ListClusters`、`elasticloadbalancing:DescribeLoadBalancers`、`elasticloadbalancing:DescribeTargetGroups`、`cloudfront:ListDistributions`、`lambda:ListFunctions`、`globalaccelerator:ListAccelerators`、`globalaccelerator:ListListeners`、`globalaccelerator:ListEndpointGroups`
