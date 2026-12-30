# 多云配置拆分与自动探测说明（`conf/input.tencentcloud/`）

Categraf 加载插件配置目录时，会按文件名顺序将目录下所有 `*.toml` 文件拼接合并后解析，忽略 `.example` / `.disabled` 后缀文件。本目录按「**全局头 + 云厂商/账号独立文件**」解耦组织，并支持**部署期自动探测启停**与**运行期自适应模式**双层保障。

| 文件 | 作用 | 默认状态 |
| :--- | :--- | :--- |
| `00_global.toml` | 插件级全局 `interval = 60`（**必须保持 `00_` 置顶**） | 默认启用 |
| `10_tencent.toml` | 腾讯云账号采集配置（仅含 `[[instances]]` 块） | 默认启用 |
| `20_aliyun.toml.example` | 阿里云账号采集模板（仅含 `[[instances]]` 块） | 按环境/凭证自动或手动启用 |
| `30_aws.toml.example` | AWS 账号采集模板（仅含 `[[instances]]` 块） | 按环境/凭证自动或手动启用 |

## 1. 部署期自动判断启停（推荐）

执行 `scripts/auto_configure.sh`，自动探测当前宿主机云厂商（腾讯云 CVM / 阿里云 ECS / AWS EC2 / 自建机房）、实例角色及已配置的环境变量凭证，自动启用对应云的 `*.toml` 并禁用未命中的云模板：

```bash
# 先干跑预览探测结果与启停计划（不改文件）
bash scripts/auto_configure.sh --conf-dir /opt/categraf/conf/input.tencentcloud --dry-run

# 实际应用（可附加 --env-file /etc/categraf/cloud.env 扫描已配置的云凭证键）
bash scripts/auto_configure.sh --conf-dir /opt/categraf/conf/input.tencentcloud

# 手动覆盖示例：强制启用腾讯云 + 阿里云、禁用 AWS
bash scripts/auto_configure.sh --conf-dir /opt/categraf/conf/input.tencentcloud --enable tencent,aliyun --disable aws
```

## 2. 运行期自适应模式（原生 Go 内置）

每个云配置块均支持以下 3 个自适应开关（模板默认已开启）：
- `auth_mode = "auto"`：优先使用环境变量/静态凭证；若未提供且当前宿主机属于同云厂商并已绑定实例角色（CVM CAM / ECS RAM / EC2 IMDSv2），自动切换零密钥角色认证。
- `endpoint_mode = "auto"`：进程启动时探测宿主机云环境，同云厂商自动走 VPC 内网域名，跨云自动走公网域名。
- `auto_skip_unconfigured = true`：若某云模板既无凭证又无匹配宿主角色，优雅跳过并打印 `INFO` 日志，不影响其他已配置云厂商采集。

## 3. 多账号扩展规范

- 每个项目/子账号可独立拆分为 `11_tencent_<project>.toml`、`21_aliyun_<project>.toml` 等文件，各自独立设置 `account`、环境变量与 `labels = { product = "..." }`。
- 切勿在子文件中重复写顶层 `interval`，所有顶层插件字段统一保留在 `00_global.toml`，子文件以 `[[instances]]` 开头。
