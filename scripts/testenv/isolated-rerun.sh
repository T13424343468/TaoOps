#!/usr/bin/env bash
# TaoOps 出包日「隔离复跑留证」工具（2026-11-30 后台固化）。
# 背景：dotnet 全量跑存在共享进程夹具偶发红（K8s/Trend 用例类，11-29~11-30 挂账观察），
#       隔离复跑全绿是既有红账口径。本脚本把「隔离复跑」固化为可核验收据：
#       逐条复跑指定用例，产出 docs/pack-gate/isolated-rerun-<date>.txt 回执
#       （含提交号+时间戳+逐条结果），供出包硬闸第 3 项（全测绿回执）配套留证。
#
# 用法:
#   scripts/testenv/isolated-rerun.sh <FQN列表文件>          # 每行一个 FullyQualifiedName
#   scripts/testenv/isolated-rerun.sh FQN1 [FQN2 ...]        # 直接传用例名（支持 ~ 模糊匹配语义）
#   scripts/testenv/isolated-rerun.sh --list-only <文件>     # 只生成回执模板不跑（预登记用例清单）
#
# 依赖: dotnet 10（/root/workspace/.dotnet），仓内 server/tests/TaoOps.Server.Tests.csproj。
# 注意: 检测到其他 dotnet test 进程在跑时拒绝执行（避免同仓构建互踩）；
#       测试口径与全量一致（-m:1 + 禁集合并行）。
set -uo pipefail

REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
TESTS_DIR="${REPO}/server/tests/TaoOps.Server.Tests.csproj"
RECEIPT_DIR="${REPO}/docs/pack-gate"
TODAY="$(date +%Y-%m-%d)"
RECEIPT="${RECEIPT_DIR}/isolated-rerun-${TODAY}.txt"
export DOTNET_ROOT="${DOTNET_ROOT:-/root/workspace/.dotnet}"
export PATH="${DOTNET_ROOT}:${PATH}"

fail() { echo "[隔离复跑] $1" >&2; exit 1; }

[[ -f "${TESTS_DIR}" ]] || fail "测试项目不存在：${TESTS_DIR}"
[[ -x "${DOTNET_ROOT}/dotnet" ]] || fail "dotnet 不在位：${DOTNET_ROOT}/dotnet"

LIST_ONLY=0
if [[ "${1:-}" == "--list-only" ]]; then LIST_ONLY=1; shift; fi
[[ $# -ge 1 ]] || fail "用法: $0 <FQN列表文件|FQN...>（--list-only 只登记不跑）"

# 收集用例清单：单参数且是文件 → 逐行读；否则按参数逐个
CASES=()
if [[ $# -eq 1 && -f "$1" ]]; then
  mapfile -t CASES < <(grep -v '^\s*#' "$1" | grep -v '^\s*$')
else
  CASES=("$@")
fi
[[ ${#CASES[@]} -ge 1 ]] || fail "用例清单为空"

# 冲突守卫：同仓并发测试互踩
if pgrep -f "dotnet.*test" >/dev/null 2>&1; then
  fail "检测到其他 dotnet test 进程在跑，拒绝并发（稍后重试或先收尾对方）"
fi

HEAD_ID="$(git -C "${REPO}" rev-parse HEAD)"
DIRTY="$(git -C "${REPO}" status --porcelain | head -3)"

if [[ ${LIST_ONLY} -eq 1 ]]; then
  mkdir -p "${RECEIPT_DIR}"
  { echo "# 隔离复跑回执（预登记，未执行）"
    echo "date=${TODAY}"
    echo "commit=${HEAD_ID}"
    echo "cases=${#CASES[@]}"
    printf '%s\n' "${CASES[@]}"
  } > "${RECEIPT}"
  echo "[隔离复跑] 预登记 ${#CASES[@]} 条 → ${RECEIPT}"
  exit 0
fi

mkdir -p "${RECEIPT_DIR}"
OUT="${RECEIPT}.work"
{
  echo "# 隔离复跑回执（共享夹具偶发红留证口径）"
  echo "date=${TODAY}"
  echo "started=$(date '+%F %T%z')"
  echo "commit=${HEAD_ID}"
  [[ -n "${DIRTY}" ]] && echo "dirty=工作区有未提交改动：${DIRTY}"
  echo "invocation=dotnet test -m:1 -- RunConfiguration.DisableTestParallelization=true（逐条隔离）"
} > "${OUT}"

PASS=0; FAILN=0; FAILED_CASES=()
i=0
for fqn in "${CASES[@]}"; do
  i=$((i+1))
  echo "case_${i}=${fqn}" >> "${OUT}"
  echo "[隔离复跑] (${i}/${#CASES[@]}) ${fqn}"
  if dotnet test "${TESTS_DIR}" -m:1 --nologo -v q \
       --filter "FullyQualifiedName~${fqn}" \
       -- RunConfiguration.DisableTestParallelization=true \
       >> "${OUT}" 2>&1; then
    echo "case_${i}_result=PASS" >> "${OUT}"
    PASS=$((PASS+1))
  else
    echo "case_${i}_result=FAIL" >> "${OUT}"
    FAILN=$((FAILN+1)); FAILED_CASES+=("${fqn}")
  fi
done

{
  echo "finished=$(date '+%F %T%z')"
  echo "summary=pass=${PASS} fail=${FAILN}"
  if [[ ${FAILN} -eq 0 ]]; then
    echo "verdict=隔离复跑全绿（${PASS}/${#CASES[@]}），提交 ${HEAD_ID::12} 口径下偶发红排除留证"
  else
    printf -v joined '%s, ' "${FAILED_CASES[@]}"
    echo "verdict=存在复跑失败：${joined%, }——非夹具偶发，按真实缺陷处置"
  fi
} >> "${OUT}"
mv "${OUT}" "${RECEIPT}"

if [[ ${FAILN} -eq 0 ]]; then
  echo "[隔离复跑] 全绿 ${PASS}/${#CASES[@]}，回执：${RECEIPT}"
else
  echo "[隔离复跑] ${FAILN} 条复跑仍红，见 ${RECEIPT}" >&2
  exit 1
fi
