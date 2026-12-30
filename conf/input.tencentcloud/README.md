# 多云配置拆分说明（`conf/input.tencentcloud/`）

Categraf 加载插件配置目录时，会按文件名顺序将目录下所有 `*.toml` 文件拼接合并后解析，忽略 `.example` / `.disabled` 后缀文件。因此本目录按「**全局头 + 云厂商/账号独立文件**」解耦组织：

| 文件 | 作用 | 启用方式 |
| :--- | :--- | :--- |
| `00_global.toml` | 定义插件级全局 `interval = 60`（**必须保持 `00_` 排在最前**） | 默认启用 |
| `10_tencent.toml` | 腾讯云账号采集配置（仅含 `[[instances]]` 块） | 默认启用 |
| `20_aliyun.toml.example` | 阿里云账号采集模板（仅含 `[[instances]]` 块） | `cp 20_aliyun.toml.example 20_aliyun.toml` |
| `30_aws.toml.example` | AWS 账号采集模板（仅含 `[[instances]]` 块） | `cp 30_aws.toml.example 30_aws.toml` |

## 多账号与灰度启停最佳实践

1. **多账号隔离**：每个项目/子账号单独一份文件（例如 `11_tencent_game.toml`、`21_aliyun_overseas.toml`），各自独立设置 `account`、环境变量密钥与 `labels = { product = "..." }`。
2. **安全停用某个云/账号**：将对应文件重命名为 `*.toml.disabled` 并重载 Categraf，无需注释代码，也不影响其他云厂商采集。
3. **跨云网络注意事项**：
   - 仅当采集器部署在对应云厂商 VPC 内时，才开启该账号的 `use_internal_endpoint = true` 与 `use_instance_role = true`；
   - 跨云访问其他云厂商时，保持 `use_internal_endpoint = false`、`use_instance_role = false`，海外端点建议设置 `timeout = "15s"`。
4. **切勿在子文件中重复写顶层 `interval`**：所有顶层插件字段统一放在 `00_global.toml`，子文件必须以 `[[instances]]` 开头。
