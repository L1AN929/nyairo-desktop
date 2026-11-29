#!/usr/bin/env bash
# 首次启动引导：把 v0.3.0-rc1 装到独立目录并配好。
#
# 设计原则（对应用户要求"像正式软件"）：
#   1. 幂等：每一步都先检查再动作，重复执行安全
#   2. 隔离：只用 NYAIRO_ROOT / NYAIRO_PROFILE，绝不碰 ~/.nyairo
#   3. 可恢复：任何一步失败都能重跑，不留下半截状态
#   4. 报真相：每步输出机器可读的 JSON 行，界面据此显示
#
# 用法：
#   bash bootstrap.sh                  # 全流程
#   bash bootstrap.sh --step env       # 只跑某一步

set -uo pipefail

# ── 路径（全部可覆盖，默认跟随当前 WSL 用户 $HOME）───────────────
NYAIRO_ROOT="${NYAIRO_ROOT:-${HOME:-/root}/nyairo-v051}"
NYAIRO_PROFILE="${NYAIRO_PROFILE:-${HOME:-/root}/.nyairo-rc1}"
NYAIRO_REPO="${NYAIRO_REPO:-/mnt/d/nyairo-rc1-body-backend}"
RCTAG="${NYAIRO_RCTAG:-v0.9.0}"
API_PORT="${NYAIRO_API_PORT:-8642}"
UV_VERSION="${NYAIRO_UV_VERSION:-0.11.6}"
SESSION_KEY="agent:main:api_server:dm:local-owner"

# uv / git 都可能在别处，逐个探测，找到就用
find_tool() {
  local name="$1"; shift
  local c
  c=$(command -v "$name" 2>/dev/null || true)
  [ -n "$c" ] && { echo "$c"; return 0; }
  local p
  for p in "$@"; do
    [ -x "$p" ] && { echo "$p"; return 0; }
  done
  return 1
}

UV=$(find_tool uv "$HOME/.local/bin/uv" /root/.local/bin/uv /usr/local/bin/uv) || true
GIT_EXE=$(find_tool git.exe "/mnt/c/Program Files/Git/cmd/git.exe" "/mnt/c/Program Files (x86)/Git/cmd/git.exe") || true

emit() { printf '{"step":"%s","status":"%s","detail":"%s"}\n' "$1" "$2" "${3:-}"; }
die()  { emit "$1" "fail" "${2:-}"; exit 1; }

venv_py() { echo "$NYAIRO_ROOT/vendor/hermes/.venv/bin/python"; }

# ── 1. 取源码 ─────────────────────────────────────────────────
#
# 两条路，优先本地（开发时快），没有就下载官方发布包（新用户走这条）：
#   A. NYAIRO_LOCAL_SRC 指向一个 Windows 路径的 git 仓库 → git archive
#   B. 从 GitHub releases 下载 zip + sha256 校验 → 解压
#
# 为什么不再默认用本地仓库：git.exe 不认 WSL 路径（/mnt/d/...），
# 早先那版对任何"没有本地 worktree"的用户都是直接失败。

TMPDIR="${TMPDIR:-/tmp}"
GH_REPO="L1AN929/nyairo"
REL_VERSION="${NYAIRO_RELEASE_VERSION:-v0.9.0}"

step_source() {
  if [ -f "$NYAIRO_ROOT/scripts/verify_manifest.py" ]; then
    emit source ok "已存在，跳过"
    return 0
  fi
  mkdir -p "$NYAIRO_ROOT"
  emit source running "准备源码 $REL_VERSION…"

  # A. 本地仓库（仅当显式给了 Windows 路径）
  if [ -n "${NYAIRO_LOCAL_SRC:-}" ] && [ -x "$GIT_EXE" ]; then
    local tmpwin
    tmpwin="$(cygpath -w "$NYAIRO_ROOT" 2>/dev/null || echo '')"
    [ -n "$tmpwin" ] || tmpwin='C:\Windows\Temp'
    local tarp="${TMPDIR:-/tmp}/nyairo-src.tar"
    emit source running "从本地仓库导出…"
    "$GIT_EXE" -C "$NYAIRO_LOCAL_SRC" archive --format=tar "$RCTAG" -o "$tarp" \
      || die source "git archive 失败"
    tar -xf "$tarp" -C "$NYAIRO_ROOT" || die source "解压失败"
    rm -f "$tarp"
    emit source ok "本地导出：$(find "$NYAIRO_ROOT" -type f | wc -l) 个文件"
    return 0
  fi

  # B. 下载官方发布包
  local zip="${TMPDIR%/}/nyairo-src.zip"
  local sha_file="${TMPDIR%/}/nyairo-src.sha256"
  local base="https://github.com/$GH_REPO/releases/download/$REL_VERSION"

  command -v curl >/dev/null || die source "需要 curl"

  emit source running "下载 $REL_VERSION（约 95 MB）…"
  if ! curl -fsSL --retry 3 --connect-timeout 20 -o "$zip" "$base/nyairo-$REL_VERSION.zip" \
     || ! curl -fsSL --retry 3 --connect-timeout 20 -o "$sha_file" "$base/nyairo-$REL_VERSION.zip.sha256"; then
    rm -f "$zip" "$sha_file"
    if [ -d "$NYAIRO_REPO" ] && [ -f "$NYAIRO_REPO/scripts/verify_manifest.py" ]; then
      emit source running "远端 $REL_VERSION 尚未就绪，从本地仓库同步 ($NYAIRO_REPO)…"
      tar -C "$NYAIRO_REPO" \
        --exclude='.git' \
        --exclude='__pycache__' \
        --exclude='.pytest_cache' \
        --exclude='vendor/hermes/.venv' \
        -cf - . | tar -C "$NYAIRO_ROOT" -xf - \
        || die source "从本地仓库同步失败"
      [ -f "$NYAIRO_ROOT/scripts/verify_manifest.py" ] \
        || die source "同步后找不到 scripts/verify_manifest.py"
      emit source ok "本地仓库同步：$(find "$NYAIRO_ROOT" -type f | wc -l) 个文件"
      return 0
    fi
    if [ "$REL_VERSION" != "v0.8.0" ]; then
      REL_VERSION="v0.8.0"
      base="https://github.com/$GH_REPO/releases/download/$REL_VERSION"
      emit source running "远端包尚未就绪，回退尝试下载 $REL_VERSION…"
      curl -fsSL --retry 3 --connect-timeout 20 -o "$zip" \
          "$base/nyairo-$REL_VERSION.zip" || die source "下载失败"
      curl -fsSL --retry 3 --connect-timeout 20 -o "$sha_file" \
          "$base/nyairo-$REL_VERSION.zip.sha256" || die source "下载校验文件失败"
    else
      die source "下载失败"
    fi
  fi

  emit source running "校验…"
  local want got
  want=$(awk 'NR==1 {print tolower($1)}' "$sha_file" | tr -d '[:space:]')
  if [[ ! $want =~ ^[0-9a-f]{64}$ ]]; then
    rm -f "$zip" "$sha_file"
    die source "校验文件格式无效（需要 64 位 SHA-256）"
  fi
  if [ -n "${NYAIRO_EXPECTED_SHA256:-}" ] && [ "$want" != "${NYAIRO_EXPECTED_SHA256,,}" ]; then
    rm -f "$zip" "$sha_file"
    die source "校验值与预设签名不匹配"
  fi
  got=$(sha256sum "$zip" | awk '{print tolower($1)}')
  if [ "$want" != "$got" ]; then
    rm -f "$zip" "$sha_file"
    die source "校验失败：期望 ${want:0:12}… 实际 ${got:0:12}…"
  fi

  emit source running "解压…"
  # WSL 里通常没有 unzip，用 python 的 zipfile 并强制边界校验防目录穿越
  local py=""
  if [ -n "${UV:-}" ] && [ -x "$UV" ]; then
    py=$("$UV" python find 3.13 2>/dev/null || true)
  fi
  if [ -z "$py" ] || [ ! -x "$py" ]; then
    py=$(command -v python3 || true)
  fi
  [ -n "$py" ] || die source "找不到可用的 python3 来解压"
  "$py" - "$zip" "$NYAIRO_ROOT" <<'PYEOF' || die source "解压失败"
import os, stat, sys, zipfile
zpath, dest = sys.argv[1], os.path.realpath(sys.argv[2])
os.makedirs(dest, exist_ok=True)
with zipfile.ZipFile(zpath) as z:
    for info in z.infolist():
        mode = (info.external_attr >> 16) & 0xFFFF
        if stat.S_ISLNK(mode):
            raise SystemExit(f"refusing symlink entry in archive: {info.filename}")
        target = os.path.realpath(os.path.join(dest, info.filename))
        if os.path.commonpath([dest, target]) != dest:
            raise SystemExit(f"unsafe archive path traversal: {info.filename}")
    z.extractall(dest)
PYEOF
  rm -f "$zip" "$sha_file"

  # 发布包里如果有单一顶层目录，把内容提上来
  local entries
  entries=$(ls -A "$NYAIRO_ROOT" | wc -l)
  if [ "$entries" -eq 1 ]; then
    local only
    only=$(ls -A "$NYAIRO_ROOT" | head -1)
    if [ -d "$NYAIRO_ROOT/$only" ]; then
      ( shopt -s dotglob; mv "$NYAIRO_ROOT/$only"/* "$NYAIRO_ROOT"/ 2>/dev/null )
      rmdir "$NYAIRO_ROOT/$only" 2>/dev/null || true
    fi
  fi

  [ -f "$NYAIRO_ROOT/scripts/verify_manifest.py" ] \
    || die source "解压后找不到 scripts/verify_manifest.py"
  emit source ok "$REL_VERSION：$(find "$NYAIRO_ROOT" -type f | wc -l) 个文件"
}

# ── 2. 校验与依赖 ─────────────────────────────────────────────
ensure_uv() {
  if [ -n "${UV:-}" ] && [ -x "$UV" ]; then
    return 0
  fi
  emit deps running "安装 uv 工具链（首次准备）…"
  command -v curl >/dev/null || die deps "需要 curl 来下载 uv"
  local machine uv_arch uv_asset uv_sha tmpuv
  machine=$(uname -m)
  case "$machine" in
    x86_64|amd64) uv_arch="x86_64" ;;
    aarch64|arm64) uv_arch="aarch64" ;;
    *) die deps "暂不支持当前 CPU 架构自动安装 uv：$machine" ;;
  esac
  [[ $UV_VERSION =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die deps "uv 版本号格式无效"
  tmpuv=$(mktemp -d "${TMPDIR%/}/nyairo-uv.XXXXXXXX") || die deps "创建临时目录失败"
  uv_asset="https://github.com/astral-sh/uv/releases/download/${UV_VERSION}/uv-${uv_arch}-unknown-linux-gnu.tar.gz"
  curl -fsSL --retry 2 --connect-timeout 20 "${uv_asset}.sha256" -o "$tmpuv/uv.sha256" \
    || { rm -rf "$tmpuv"; die deps "下载 uv 校验文件失败"; }
  uv_sha=$(awk 'NR==1 {print tolower($1)}' "$tmpuv/uv.sha256" | tr -d '[:space:]')
  if [[ ! $uv_sha =~ ^[0-9a-f]{64}$ ]]; then
    rm -rf "$tmpuv"
    die deps "uv 校验文件无效"
  fi
  curl -fsSL --retry 2 --connect-timeout 20 "$uv_asset" -o "$tmpuv/uv.tar.gz" \
    || { rm -rf "$tmpuv"; die deps "下载 uv 失败"; }
  local got_uv
  got_uv=$(sha256sum "$tmpuv/uv.tar.gz" | awk '{print tolower($1)}')
  if [ "$uv_sha" != "$got_uv" ]; then
    rm -rf "$tmpuv"
    die deps "uv 校验失败"
  fi
  mkdir -p "$tmpuv/ex" "${HOME:-/root}/.local/bin"
  tar -xzf "$tmpuv/uv.tar.gz" -C "$tmpuv/ex" || { rm -rf "$tmpuv"; die deps "解压 uv 失败"; }
  install -m 0755 "$tmpuv/ex/uv-${uv_arch}-unknown-linux-gnu/uv" "${HOME:-/root}/.local/bin/uv" \
    || { rm -rf "$tmpuv"; die deps "安装 uv 失败"; }
  if [ -f "$tmpuv/ex/uv-${uv_arch}-unknown-linux-gnu/uvx" ]; then
    install -m 0755 "$tmpuv/ex/uv-${uv_arch}-unknown-linux-gnu/uvx" "${HOME:-/root}/.local/bin/uvx" || true
  fi
  rm -rf "$tmpuv"
  UV="${HOME:-/root}/.local/bin/uv"
}

step_deps() {
  local py
  if [ -x "$NYAIRO_ROOT/vendor/hermes/.venv/bin/python" ]; then
    emit deps ok "虚拟环境已存在，跳过"
    return 0
  fi
  ensure_uv
  [ -x "$UV" ] || die deps "找不到 uv"
  emit deps running "安装 Python 3.13 与依赖（约 2–5 分钟）…"
  "$UV" python install 3.13 >/tmp/nyairo-deps.log 2>&1 \
    || die deps "准备 Python 3.13 失败，见 /tmp/nyairo-deps.log"
  ( cd "$NYAIRO_ROOT" && UV_PYTHON=3.13 "$UV" sync --project vendor/hermes \
      --frozen --extra messaging --extra web ) >>/tmp/nyairo-deps.log 2>&1 \
    || die deps "依赖安装失败，见 /tmp/nyairo-deps.log"
  py=$(venv_py)
  [ -x "$py" ] || die deps "虚拟环境未生成"
  emit deps ok "$("$py" --version 2>&1)"
}

# ── 3. 个人配置目录 ───────────────────────────────────────────
step_profile() {
  if [ -f "$NYAIRO_PROFILE/chiyo/config.json" ]; then
    emit profile ok "配置已存在，保留不覆盖"
    return 0
  fi
  emit profile running "创建个人配置…"
  ( cd "$NYAIRO_ROOT" && "$(venv_py)" -B scripts/setup_profile.py \
      --home "$NYAIRO_PROFILE" --owner local-owner \
      --memory --life --allow-local-owner ) >/tmp/nyairo-profile.log 2>&1 \
    || die profile "创建失败，见 /tmp/nyairo-profile.log"
  emit profile ok "$NYAIRO_PROFILE"
}

# ── 4. 通道与绑定（这是记忆能不能写进去的关键）──────────────────
step_binding() {
  emit binding running "配置 api_server 通道…"
  "$(venv_py)" - "$NYAIRO_PROFILE" "$API_PORT" "$SESSION_KEY" <<'PY' \
    || die binding "写入配置失败"
import json, sys
from pathlib import Path
import yaml

profile = Path(sys.argv[1]); port = int(sys.argv[2]); skey = sys.argv[3]

# Hermes 侧：启用 api_server
cfg_path = profile / "config.yaml"
cfg = yaml.safe_load(cfg_path.read_text()) or {}
cfg.setdefault("context", {})["engine"] = "chiyo"
cfg.setdefault("plugins", {})["enabled"] = ["chiyo"]
# Hermes 自带记忆必须关，否则两套记忆打架
mem = cfg.setdefault("memory", {})
mem["memory_enabled"] = False
mem["user_profile_enabled"] = False
mem["provider"] = None
gw = cfg.setdefault("gateway", {})
api = gw.setdefault("api_server", {})
api["enabled"] = True
api["host"] = "127.0.0.1"
api["port"] = port
cfg_path.write_text(yaml.safe_dump(cfg, allow_unicode=True, sort_keys=False))

# chiyo 侧：把 api_server 的 dm 会话登记为授权来源
p = profile / "chiyo/config.json"
c = json.loads(p.read_text())
b = c.setdefault("gateway_bindings", {})
lst = b.setdefault("api_server", [])
if skey not in lst:
    lst.append(skey)
p.write_text(json.dumps(c, ensure_ascii=False, indent=2))
print("bound:", skey)
PY
  ensure_api_key
  emit binding ok "api_server + 会话绑定已写入，密钥就绪"
}

# ── 密钥：必须在启动之前就有 ─────────────────────────────────
#
# api_server 平台在缺少 API_SERVER_KEY 时会直接拒绝启动并退出整个网关
# （"Refusing to start: API_SERVER_KEY is required"），
# 所以生成密钥不能放在"验证"那一步 —— 那时网关已经起不来了。
ensure_api_key() {
  local envf="$NYAIRO_PROFILE/.env"
  local existing
  existing=$(grep '^API_SERVER_KEY=' "$envf" 2>/dev/null | cut -d= -f2- || true)
  if [ -n "$existing" ] && [ "${#existing}" -ge 24 ]; then
    return 0
  fi
  local key
  key=$(head -c 32 /dev/urandom | base64 | tr -d '/+=' | head -c 32)
  mkdir -p "$NYAIRO_PROFILE"
  if [ -f "$envf" ]; then
    grep -v '^API_SERVER_KEY=' "$envf" > "$envf.tmp" 2>/dev/null || true
    mv "$envf.tmp" "$envf"
  fi
  printf 'API_SERVER_KEY=%s\n' "$key" >> "$envf"
  chmod 600 "$envf"
  emit binding running "已生成通道密钥"
}

# ── 5. 启动网关 ───────────────────────────────────────────────
step_start() {
  # 必须按本实例的路径判断，不能全局匹配 'gateway run' ——
  # 否则装了第二个实例时会误判成"已在运行"，永远起不来。
  local mine="$NYAIRO_ROOT/vendor/hermes/.venv/bin/hermes gateway run"
  if pgrep -f -- "$mine" >/dev/null 2>&1; then
    emit start ok "网关已在运行"
    return 0
  fi
  emit start running "启动网关…"
  local gwlog="/tmp/nyairo-gateway-$API_PORT.log"
  ( cd "$NYAIRO_ROOT" && nohup env \
      HERMES_HOME="$NYAIRO_PROFILE" PYTHONPATH="$NYAIRO_ROOT" \
      "$NYAIRO_ROOT/vendor/hermes/.venv/bin/hermes" gateway run \
      >"$gwlog" 2>&1 & )
  # 冷启动第一次要初始化插件和工具注册，比热启动慢得多，给 120 秒
  local i
  for i in $(seq 1 120); do
    sleep 1
    if ss -lnt 2>/dev/null | grep -q ":$API_PORT"; then
      emit start ok "127.0.0.1:$API_PORT 已就绪"
      return 0
    fi
  done
  die start "网关 120 秒内未就绪，见 $gwlog"
}

# ── 6. 验证 ───────────────────────────────────────────────────
step_verify() {
  local key
  key=$(grep '^API_SERVER_KEY=' "$NYAIRO_PROFILE/.env" 2>/dev/null | cut -d= -f2-)
  if [ -z "$key" ]; then
    die verify "缺少通道密钥（binding 步骤应已生成）"
  fi
  local code
  code=$(curl -s -m 10 -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $key" "http://127.0.0.1:$API_PORT/v1/models")
  if [ "$code" = "200" ]; then
    emit verify ok "通道可用（HTTP 200）"
  else
    die verify "通道返回 $code"
  fi
}

ALL="source deps profile binding start verify"

# 用法：bootstrap.sh [step...]
#   不带参数 = 跑全部；给了名字 = 只跑那些
STEPS="$*"
if [ -z "$STEPS" ]; then
  STEPS="$ALL"
fi

for s in $STEPS; do
  case "$s" in
    source|deps|profile|binding|start|verify)
      "step_$s" || exit 1
      ;;
    all)
      for t in $ALL; do "step_$t" || exit 1; done
      ;;
    *)
      emit "$s" fail "未知步骤"
      exit 2
      ;;
  esac
done
