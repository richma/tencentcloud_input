#!/usr/bin/env bash
set -euo pipefail

# 自动探测当前宿主机云环境与已配置的多云凭证，按需启用/禁用 Categraf 插件配置模板。
# 支持：
#   - 宿主机元数据自动探测（腾讯云 CVM / 阿里云 ECS / AWS EC2 / 自建机房 onprem）
#   - 多云凭证自动探测（当前环境变量或 --env-file 只读键存在性检查，不输出任何密钥）
#   - 同云自动走内网 + 角色兜底，跨云自动走公网 + 环境变量凭证
#   - 幂等启停：未启用的云模板自动保留 .example 或重命名为 .toml.disabled，不删除已有自定义内容

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

CONF_DIR="${REPO_ROOT}/conf/input.tencentcloud"
ENV_FILE=""
FORCE_HOST=""
ENABLE_LIST=""
DISABLE_LIST=""
DRY_RUN=0

usage() {
  cat <<EOF
Usage: $0 [options]

Options:
  --conf-dir <dir>       目标配置目录（默认：${CONF_DIR}）
  --env-file <file>      可选：额外扫描该环境变量文件以判断已配置哪些云凭证（只检查键非空，不打印密钥）
  --force-host <cloud>   强制指定宿主机云环境：tencent | aliyun | aws | onprem（跳过元数据探测）
  --enable <csv>         强制启用指定云厂商，逗号分隔，例如：tencent,aliyun
  --disable <csv>        强制禁用指定云厂商，逗号分隔，例如：aws
  --dry-run              仅输出探测结果与启停计划，不修改任何文件
  -h, --help             显示帮助信息
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --conf-dir)   CONF_DIR="$2"; shift 2 ;;
    --env-file)   ENV_FILE="$2"; shift 2 ;;
    --force-host) FORCE_HOST="$2"; shift 2 ;;
    --enable)     ENABLE_LIST="$2"; shift 2 ;;
    --disable)    DISABLE_LIST="$2"; shift 2 ;;
    --dry-run)    DRY_RUN=1; shift ;;
    -h|--help)    usage; exit 0 ;;
    *)            echo "ERROR: unknown option: $1" >&2; usage >&2; exit 1 ;;
  esac
done

csv_contains() {
  local csv=",$1,"
  local needle=",$2,"
  [[ "${csv}" == *"${needle}"* ]]
}

# 检查指定环境变量名在当前进程环境或 --env-file 中是否非空（支持 KEY=VALUE 格式，不打印值）
has_var() {
  local name="$1"
  if [[ -n "${!name:-}" ]]; then
    return 0
  fi
  if [[ -n "${ENV_FILE}" && -f "${ENV_FILE}" ]]; then
    local val
    val="$(awk -F= -v k="${name}" '
      /^[[:space:]]*#/ || /^[[:space:]]*$/ { next }
      {
        key=$1
        sub(/^[[:space:]]*export[[:space:]]+/, "", key)
        gsub(/^[[:space:]]+|[[:space:]]+$/, "", key)
        if (key == k) {
          v=substr($0, index($0, "=") + 1)
          gsub(/^[[:space:]"\x27]+|[[:space:]"\x27]+$/, "", v)
          if (length(v) > 0) { print "1"; exit }
        }
      }
    ' "${ENV_FILE}")"
    [[ "${val}" == "1" ]] && return 0
  fi
  return 1
}

has_cloud_creds() {
  case "$1" in
    tencent)
      (has_var TC_SECRET_ID && has_var TC_SECRET_KEY) || \
      (has_var TENCENTCLOUD_SECRET_ID && has_var TENCENTCLOUD_SECRET_KEY)
      ;;
    aliyun)
      (has_var ALI_ACCESS_KEY_ID && has_var ALI_ACCESS_KEY_SECRET) || \
      (has_var ALIBABA_CLOUD_ACCESS_KEY_ID && has_var ALIBABA_CLOUD_ACCESS_KEY_SECRET)
      ;;
    aws)
      has_var AWS_ACCESS_KEY_ID && has_var AWS_SECRET_ACCESS_KEY
      ;;
    *) return 1 ;;
  esac
}

HOST_CLOUD="onprem"
HOST_REGION=""
HOST_HAS_ROLE=0

detect_host_cloud() {
  if [[ -n "${FORCE_HOST}" ]]; then
    HOST_CLOUD="${FORCE_HOST}"
    return
  fi

  if command -v curl >/dev/null 2>&1; then
    # 1. Tencent Cloud CVM
    if curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://metadata.tencentyun.com/latest/meta-data/instance-id" >/dev/null 2>&1; then
      HOST_CLOUD="tencent"
      HOST_REGION="$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://metadata.tencentyun.com/latest/meta-data/placement/region" 2>/dev/null || true)"
      if [[ -n "$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://metadata.tencentyun.com/latest/meta-data/cam/security-credentials/" 2>/dev/null || true)" ]]; then
        HOST_HAS_ROLE=1
      fi
      return
    fi

    # 2. Alibaba Cloud ECS
    if curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://100.100.100.200/latest/meta-data/instance-id" >/dev/null 2>&1; then
      HOST_CLOUD="aliyun"
      HOST_REGION="$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://100.100.100.200/latest/meta-data/region-id" 2>/dev/null || true)"
      if [[ -n "$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "http://100.100.100.200/latest/meta-data/ram/security-credentials/" 2>/dev/null || true)" ]]; then
        HOST_HAS_ROLE=1
      fi
      return
    fi

    # 3. AWS EC2 (IMDSv2 first, fallback IMDSv1)
    local token=""
    token="$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 -X PUT -H "X-aws-ec2-metadata-token-ttl-seconds: 60" "http://169.254.169.254/latest/api/token" 2>/dev/null || true)"
    local hdr=()
    [[ -n "${token}" ]] && hdr=(-H "X-aws-ec2-metadata-token: ${token}")
    if curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "${hdr[@]}" "http://169.254.169.254/latest/meta-data/instance-id" >/dev/null 2>&1; then
      HOST_CLOUD="aws"
      HOST_REGION="$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "${hdr[@]}" "http://169.254.169.254/latest/meta-data/placement/region" 2>/dev/null || true)"
      if [[ -n "$(curl -fsS --noproxy '*' --connect-timeout 1 --max-time 2 "${hdr[@]}" "http://169.254.169.254/latest/meta-data/iam/security-credentials/" 2>/dev/null || true)" ]]; then
        HOST_HAS_ROLE=1
      fi
      return
    fi
  fi

  # 4. Linux DMI vendor fallback
  if [[ -r /sys/class/dmi/id/sys_vendor ]]; then
    local vendor
    vendor="$(tr '[:upper:]' '[:lower:]' < /sys/class/dmi/id/sys_vendor 2>/dev/null || true)"
    case "${vendor}" in
      *tencent*)          HOST_CLOUD="tencent" ;;
      *alibaba*|*aliyun*) HOST_CLOUD="aliyun" ;;
      *amazon*)           HOST_CLOUD="aws" ;;
    esac
  fi
}

template_prefix() {
  case "$1" in
    tencent) echo "10_tencent" ;;
    aliyun)  echo "20_aliyun" ;;
    aws)     echo "30_aws" ;;
  esac
}

enable_cloud_config() {
  local cloud="$1"
  local reason="$2"
  local prefix
  prefix="$(template_prefix "${cloud}")"

  local active="${CONF_DIR}/${prefix}.toml"
  local disabled="${CONF_DIR}/${prefix}.toml.disabled"
  local example="${CONF_DIR}/${prefix}.toml.example"
  local repo_example="${REPO_ROOT}/conf/input.tencentcloud/${prefix}.toml.example"
  local repo_active="${REPO_ROOT}/conf/input.tencentcloud/${prefix}.toml"

  local endpoint_val="public"
  if [[ "${HOST_CLOUD}" == "${cloud}" ]]; then
    endpoint_val="internal"
  fi

  echo "  [ENABLE]  ${cloud} -> ${prefix}.toml (reason: ${reason}, endpoint_mode: ${endpoint_val})"
  [[ "${DRY_RUN}" -eq 1 ]] && return

  mkdir -p "${CONF_DIR}"
  if [[ -f "${active}" ]]; then
    : # Preserve existing customized config
  elif [[ -f "${disabled}" ]]; then
    mv "${disabled}" "${active}"
  elif [[ -f "${example}" ]]; then
    cp "${example}" "${active}"
  elif [[ -f "${repo_example}" ]]; then
    cp "${repo_example}" "${active}"
  elif [[ -f "${repo_active}" ]]; then
    cp "${repo_active}" "${active}"
  else
    echo "  WARN: no template found for ${cloud}" >&2
    return
  fi

  # 自动校准同云内网 / 跨云公网模式（仅更新 endpoint_mode 行，不破坏用户自定义指标）
  if grep -q '^endpoint_mode[[:space:]]*=' "${active}"; then
    sed -i "s|^endpoint_mode[[:space:]]*=.*|endpoint_mode = \"${endpoint_val}\"|" "${active}"
  fi
}

disable_cloud_config() {
  local cloud="$1"
  local reason="$2"
  local prefix
  prefix="$(template_prefix "${cloud}")"

  local active="${CONF_DIR}/${prefix}.toml"
  local disabled="${CONF_DIR}/${prefix}.toml.disabled"

  if [[ -f "${active}" ]]; then
    echo "  [DISABLE] ${cloud} -> rename ${prefix}.toml to ${prefix}.toml.disabled (reason: ${reason})"
    if [[ "${DRY_RUN}" -eq 0 ]]; then
      mv "${active}" "${disabled}"
    fi
  else
    echo "  [SKIP]    ${cloud} remains disabled (reason: ${reason})"
  fi
}

detect_host_cloud

echo "=== Multi-Cloud Auto-Configure ==="
echo "  Config dir : ${CONF_DIR}"
echo "  Host cloud : ${HOST_CLOUD}${HOST_REGION:+ (region=${HOST_REGION})}, host_role=${HOST_HAS_ROLE}"
[[ "${DRY_RUN}" -eq 1 ]] && echo "  Mode       : DRY-RUN (no files modified)"

any_creds=0
for c in tencent aliyun aws; do
  if has_cloud_creds "${c}"; then
    any_creds=1
  fi
done

for cloud in tencent aliyun aws; do
  if csv_contains "${DISABLE_LIST}" "${cloud}"; then
    disable_cloud_config "${cloud}" "explicit --disable"
    continue
  fi
  if csv_contains "${ENABLE_LIST}" "${cloud}"; then
    enable_cloud_config "${cloud}" "explicit --enable"
    continue
  fi
  if has_cloud_creds "${cloud}"; then
    enable_cloud_config "${cloud}" "credentials detected"
    continue
  fi
  if [[ "${HOST_CLOUD}" == "${cloud}" && "${HOST_HAS_ROLE}" -eq 1 ]]; then
    enable_cloud_config "${cloud}" "host instance role detected"
    continue
  fi
  if [[ "${HOST_CLOUD}" == "${cloud}" && "${any_creds}" -eq 0 ]]; then
    enable_cloud_config "${cloud}" "host cloud detected (starter template)"
    continue
  fi
  disable_cloud_config "${cloud}" "not host cloud and no credentials detected"
done

# Ensure 00_global.toml exists whenever at least one cloud is active
if [[ "${DRY_RUN}" -eq 0 && ! -f "${CONF_DIR}/00_global.toml" && -f "${REPO_ROOT}/conf/input.tencentcloud/00_global.toml" ]]; then
  cp "${REPO_ROOT}/conf/input.tencentcloud/00_global.toml" "${CONF_DIR}/00_global.toml"
fi

echo "=== Done ==="
