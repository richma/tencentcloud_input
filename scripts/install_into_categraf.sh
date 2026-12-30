#!/usr/bin/env bash
set -euo pipefail

CATEGRAF_DIR=""
AUTO_CONFIGURE=0
AUTO_ARGS=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --auto-configure) AUTO_CONFIGURE=1; shift ;;
    --dry-run|--env-file|--force-host|--enable|--disable)
      if [[ "$1" == "--dry-run" ]]; then
        AUTO_ARGS+=("$1"); shift
      else
        AUTO_ARGS+=("$1" "$2"); shift 2
      fi
      ;;
    -h|--help)
      echo "Usage: $0 <path-to-categraf-repo> [--auto-configure] [--env-file <file>] [--enable <csv>] [--disable <csv>] [--dry-run]"
      exit 0
      ;;
    *)
      if [[ -z "${CATEGRAF_DIR}" ]]; then
        CATEGRAF_DIR="$1"; shift
      else
        echo "ERROR: unexpected argument: $1" >&2; exit 1
      fi
      ;;
  esac
done

if [[ -z "${CATEGRAF_DIR}" ]]; then
  echo "Usage: $0 <path-to-categraf-repo> [--auto-configure]" >&2
  exit 1
fi

SRC_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CATEGRAF_DIR="$(cd "${CATEGRAF_DIR}" && pwd)"

if [[ ! -f "${CATEGRAF_DIR}/go.mod" ]] || [[ ! -f "${CATEGRAF_DIR}/agent/metrics_agent.go" ]]; then
  echo "ERROR: ${CATEGRAF_DIR} does not look like a flashcatcloud/categraf repository." >&2
  exit 1
fi

TARGET_PLUGIN_DIR="${CATEGRAF_DIR}/inputs/tencentcloud"
TARGET_CONF_DIR="${CATEGRAF_DIR}/conf/input.tencentcloud"
AGENT_FILE="${CATEGRAF_DIR}/agent/metrics_agent.go"
IMPORT_LINE=$'\t_ "flashcat.cloud/categraf/inputs/tencentcloud"'

echo "[1/3] Syncing native Go plugin sources to ${TARGET_PLUGIN_DIR}..."
mkdir -p "${TARGET_PLUGIN_DIR}"
rm -rf "${TARGET_PLUGIN_DIR}/internal"
cp -f "${SRC_DIR}/cloud.go" "${TARGET_PLUGIN_DIR}/"
cp -R "${SRC_DIR}/internal" "${TARGET_PLUGIN_DIR}/internal"
cp -f "${SRC_DIR}/README.md" "${TARGET_PLUGIN_DIR}/README.md"

echo "[2/3] Syncing decoupled multi-cloud configuration templates to ${TARGET_CONF_DIR}..."
mkdir -p "${TARGET_CONF_DIR}"
for src_file in "${SRC_DIR}/conf/input.tencentcloud/"*; do
  base="$(basename "${src_file}")"
  dst_file="${TARGET_CONF_DIR}/${base}"
  if [[ "${base}" == *.toml ]] && [[ -f "${dst_file}" ]]; then
    cp -f "${src_file}" "${dst_file}.example"
    echo "  -> Existing ${base} preserved; wrote latest template to ${base}.example"
  else
    cp -f "${src_file}" "${dst_file}"
  fi
done

echo "[3/3] Registering plugin import in ${AGENT_FILE}..."
if grep -Fq '"flashcat.cloud/categraf/inputs/tencentcloud"' "${AGENT_FILE}"; then
  echo "  -> Already registered in ${AGENT_FILE}"
else
  BACKUP_FILE="${AGENT_FILE}.bak.$(date +%Y%m%d-%H%M%S)"
  cp "${AGENT_FILE}" "${BACKUP_FILE}"
  echo "  -> Backup saved: ${BACKUP_FILE}"

  if grep -Fq '"flashcat.cloud/categraf/inputs/aliyun"' "${AGENT_FILE}"; then
    awk -v line="${IMPORT_LINE}" '
      { print }
      /"flashcat\.cloud\/categraf\/inputs\/aliyun"/ && !done { print line; done=1 }
    ' "${BACKUP_FILE}" > "${AGENT_FILE}"
  else
    awk -v line="${IMPORT_LINE}" '
      { print }
      /auto registry/ && !done { print line; done=1 }
    ' "${BACKUP_FILE}" > "${AGENT_FILE}"
  fi
fi

if [[ "${AUTO_CONFIGURE}" -eq 1 ]]; then
  echo "[4/4] Auto-detecting cloud host environment and enabling matching configs..."
  bash "${SRC_DIR}/scripts/auto_configure.sh" --conf-dir "${TARGET_CONF_DIR}" "${AUTO_ARGS[@]}"
fi

cat <<EOF

Done! Next steps inside ${CATEGRAF_DIR}:
  1. Run tests:
     cd "${CATEGRAF_DIR}" && go test -race -v ./inputs/tencentcloud/...
  2. Build Categraf binary (zero go.mod changes needed):
     cd "${CATEGRAF_DIR}" && go build -o categraf .
  3. Auto-enable/disable cloud templates for the current host (preview with --dry-run):
     bash "${SRC_DIR}/scripts/auto_configure.sh" --conf-dir "${TARGET_CONF_DIR}" --dry-run
  4. Dry-run verify against cloud APIs:
     cd "${CATEGRAF_DIR}" && ./categraf --inputs tencentcloud --test --debug
EOF
