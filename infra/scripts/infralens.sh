#!/usr/bin/env bash
# InfraLens 運行環境：一指令建置、升級與停止。用法見 `infra/scripts/infralens.sh help`。
set -euo pipefail

# upgrade 會切換 git 版本，期間改由暫存複本執行，INFRALENS_REPO 指回原專案。
REPO_DIR="${INFRALENS_REPO:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
INFRA_DIR="$REPO_DIR/infra"
DB="$INFRA_DIR/scripts/db.sh"
RUN_DIR="$INFRA_DIR/run"
PID_FILE="$RUN_DIR/infralens.pid"
LOG_FILE="$RUN_DIR/infralens.log"
BUILD_LOG="$RUN_DIR/build.log"
CRED_FILE="$RUN_DIR/initial-admin.txt"
BIN="$REPO_DIR/bin/infralens"

log()  { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
step() { printf '\n\033[1;32m[%s]\033[0m %s\n' "$1" "$2"; }
warn() { printf '\033[1;33m注意：\033[0m%s\n' "$*" >&2; }
die()  { printf '\033[1;31m錯誤：\033[0m%s\n' "$*" >&2; exit 1; }

# --- 設定 -------------------------------------------------------------------

load_env() {
  [[ -f "$INFRA_DIR/.env" ]] || die "找不到 infra/.env，請先執行 bootstrap"
  set -a
  # shellcheck disable=SC1091
  source "$INFRA_DIR/.env"
  set +a
  ADDR="${INFRALENS_ADDR:-127.0.0.1:8787}"
  # 本機健康檢查：設定 TLS 時改用 https，並略過憑證檢查（憑證是給公開網址用的）。
  # 只寫連接埠（:8443）時以 0.0.0.0 連回本機，與服務認得的 Host 一致。
  local probe_host="$ADDR"
  [[ "$probe_host" == :* ]] && probe_host="0.0.0.0$probe_host"
  if [[ -n "${INFRALENS_TLS_CERT:-}" ]]; then
    PROBE_URL="https://$probe_host"; CURL_K=1
  else
    PROBE_URL="http://$probe_host"; CURL_K=
  fi
  SERVICE_URL="${INFRALENS_PUBLIC_URL:-$PROBE_URL}"
  DATABASE_URL="postgres://infralens_app:${INFRALENS_APP_PASSWORD}@127.0.0.1:${POSTGRES_PORT:-5432}/${POSTGRES_DB:-infralens}?sslmode=disable"
  export DATABASE_URL
}

version() { git -C "$REPO_DIR" describe --tags --always --dirty 2>/dev/null || echo "未知版本"; }

random_secret() { openssl rand -base64 30 | LC_ALL=C tr -dc 'A-Za-z0-9' | cut -c1-20; }

# --- 環境檢查 ---------------------------------------------------------------

need() { command -v "$1" >/dev/null 2>&1 || die "找不到 $1，$2"; }

check_prereqs() {
  need git "請安裝 Git"
  need docker "請安裝 Docker Desktop 或 Docker Engine"
  need go "請安裝 Go 1.25 以上（https://go.dev/dl/）"
  need node "請安裝 Node.js 24"
  need npm "請安裝 npm 11（隨 Node.js 安裝）"
  need openssl "請安裝 openssl"
  need shasum "請安裝提供 shasum 的 perl 套件"
  need curl "請安裝 curl"
  docker info >/dev/null 2>&1 || die "Docker daemon 未啟動，請先開啟 Docker Desktop"
  docker compose version >/dev/null 2>&1 || die "需要 Docker Compose v2（docker compose 指令）"
  local gov major minor
  gov="$(go env GOVERSION)"; gov="${gov#go}"
  major="${gov%%.*}"; minor="${gov#*.}"; minor="${minor%%.*}"
  if (( major < 1 || (major == 1 && minor < 25) )); then
    die "Go 版本為 ${gov}，需要 1.25 以上"
  fi
  local nodev; nodev="$(node -v)"; nodev="${nodev#v}"
  (( ${nodev%%.*} >= 24 )) || warn "Node.js 版本為 ${nodev}，建議使用 24 以上"
  log "環境檢查通過：Go ${gov}、Node.js ${nodev}、$(docker compose version --short 2>/dev/null | sed 's/^/Compose /')"
}

# --- 建置 -------------------------------------------------------------------

# npm ci 只在 package-lock.json 變更後執行，加快重複建置。
# 失敗時回傳非零，由呼叫端決定是否切回原版本。
install_deps() {
  local stamp="$REPO_DIR/node_modules/.infralens-lock" sum
  sum="$(shasum -a 256 "$REPO_DIR/package-lock.json" | awk '{print $1}')"
  if [[ -f "$stamp" && "$(cat "$stamp")" == "$sum" ]]; then
    log "前端依賴未變更，略過 npm ci"
  else
    log "安裝前端依賴（npm ci）"
    (cd "$REPO_DIR" && npm ci --no-audit --no-fund >>"$BUILD_LOG" 2>&1) || return 1
    echo "$sum" >"$stamp"
  fi
  log "下載 Go 模組"
  (cd "$REPO_DIR" && go mod download >>"$BUILD_LOG" 2>&1) || return 1
}

build_failed() {
  tail -n 30 "$BUILD_LOG" >&2 || true
  die "$1 失敗，完整紀錄見 infra/run/build.log${2:+。$2}"
}

# 建置到 bin/infralens.new；成功後才替換，建置期間不影響執行中的服務。
build_binary() {
  log "建置前端"
  (cd "$REPO_DIR" && npm run build >>"$BUILD_LOG" 2>&1) || return 1
  log "編譯執行檔"
  (cd "$REPO_DIR" && go build -trimpath -o "$BIN.new" . >>"$BUILD_LOG" 2>&1) || return 1
}

# --- 服務程序 ---------------------------------------------------------------

running_pid() {
  [[ -f "$PID_FILE" ]] || return 1
  local pid; pid="$(cat "$PID_FILE")"
  if kill -0 "$pid" 2>/dev/null && ps -p "$pid" -o command= | grep -q "bin/infralens"; then
    echo "$pid"
  else
    rm -f "$PID_FILE"
    return 1
  fi
}

wait_ready() {
  local pid="$1" i
  for i in $(seq 1 60); do
    if curl -fsS ${CURL_K:+-k} "$PROBE_URL/api/status" 2>/dev/null | grep -q '"database":true'; then
      return 0
    fi
    if ! kill -0 "$pid" 2>/dev/null; then
      rm -f "$PID_FILE"
      tail -n 20 "$LOG_FILE" >&2 || true
      die "服務啟動失敗，完整紀錄見 infra/run/infralens.log"
    fi
    sleep 0.5
  done
  die "服務在 30 秒內沒有回應，請查看 infra/run/infralens.log"
}

cmd_start() {
  load_env
  if pid="$(running_pid)"; then
    log "服務已在執行（PID ${pid}）：$SERVICE_URL"
    return
  fi
  [[ -x "$BIN" ]] || die "找不到 bin/infralens，請先執行 bootstrap"
  NO_MIGRATE=1 "$DB" up >/dev/null
  mkdir -p "$RUN_DIR"
  log "啟動服務 $(version)"
  printf '\n----- %s 啟動 %s -----\n' "$(date '+%F %T')" "$(version)" >>"$LOG_FILE"
  nohup "$BIN" -no-open -addr "$ADDR" >>"$LOG_FILE" 2>&1 &
  local pid=$!
  echo "$pid" >"$PID_FILE"
  wait_ready "$pid"
  log "服務已啟動（PID ${pid}）：$SERVICE_URL"
}

# 送出 SIGTERM 讓程序完成處理中的請求，15 秒後仍未結束才強制停止。
terminate() {
  local pid="$1" i
  kill -TERM "$pid" 2>/dev/null || return 0
  for i in $(seq 1 30); do
    kill -0 "$pid" 2>/dev/null || return 0
    sleep 0.5
  done
  warn "PID $pid 在 15 秒內未結束，強制停止"
  kill -KILL "$pid" 2>/dev/null || true
}

cmd_stop() {
  local pid
  if ! pid="$(running_pid)"; then
    log "服務未在執行"
    return
  fi
  log "停止服務（PID ${pid}）"
  terminate "$pid"
  rm -f "$PID_FILE"
  log "服務已停止"
}

proc_cwd() { lsof -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p' | head -n 1; }

# 列出屬於本專案、但不是由此腳本管理的程序（每行「PID 說明」）：
# - 本專案的 bin/infralens（手動執行、測試或其他工具啟動；前端由同一程序提供）
# - 在本專案目錄執行的 esbuild（前端建置監看）
project_processes() {
  local pid cmd exe cwd managed=""
  managed="$(running_pid 2>/dev/null || true)"
  while read -r pid; do
    [[ -n "$pid" && "$pid" != "$$" && "$pid" != "$managed" ]] || continue
    cmd="$(ps -p "$pid" -o command= 2>/dev/null)" || continue
    exe="${cmd%% *}"
    case "$exe" in
      "$BIN"|"$BIN.new") ;;
      /*) continue ;;
      bin/infralens|./bin/infralens|bin/infralens.new|./bin/infralens.new)
        cwd="$(proc_cwd "$pid")"
        [[ "$cwd" == "$REPO_DIR" ]] || continue ;;
      *) continue ;;
    esac
    echo "$pid InfraLens：${cmd}"
  done < <(pgrep -f 'bin/infralens' 2>/dev/null || true)
  while read -r pid; do
    [[ -n "$pid" ]] || continue
    cwd="$(proc_cwd "$pid")"
    [[ "$cwd" == "$REPO_DIR" || "$cwd" == "$REPO_DIR"/* ]] || continue
    cmd="$(ps -p "$pid" -o command= 2>/dev/null)" || continue
    echo "$pid 前端建置：${cmd}"
  done < <(pgrep -f 'esbuild' 2>/dev/null || true)
}

cmd_restart() { cmd_stop; cmd_start; }

# 第一次建置時建立管理員。密碼可由 INFRALENS_ADMIN_PASSWORD 指定，否則隨機產生
# 並存於 infra/run/initial-admin.txt（僅擁有者可讀）。
ensure_admin() {
  local count
  count="$("$DB" psql owner -X -A -t -c \
    "SELECT count(*) FROM users WHERE password_hash IS NOT NULL AND disabled_at IS NULL AND is_admin" </dev/null | tr -d '[:space:]')"
  if [[ "$count" != 0 ]]; then
    log "已有管理員帳號，略過建立"
    return
  fi
  local user="${INFRALENS_ADMIN_USER:-admin}" pass="${INFRALENS_ADMIN_PASSWORD:-}" generated=0
  if [[ -z "$pass" ]]; then
    pass="$(random_secret)"
    generated=1
  fi
  INFRALENS_PASSWORD="$pass" "$BIN" -create-admin "$user" >/dev/null
  if (( generated )); then
    mkdir -p "$RUN_DIR"
    (umask 077; printf '帳號：%s\n密碼：%s\n建立時間：%s\n' "$user" "$pass" "$(date '+%F %T')" >"$CRED_FILE")
    ADMIN_CREATED="帳號 ${user}，密碼 ${pass}（已存於 infra/run/initial-admin.txt，登入後請變更密碼並刪除此檔）"
  else
    ADMIN_CREATED="帳號 ${user}，密碼為 INFRALENS_ADMIN_PASSWORD 指定的值"
  fi
}

# --- 一指令操作 -------------------------------------------------------------

cmd_bootstrap() {
  mkdir -p "$RUN_DIR"
  : >"$BUILD_LOG"
  ADMIN_CREATED=""
  step 1/5 "檢查環境"
  check_prereqs
  step 2/5 "安裝依賴"
  install_deps || build_failed "安裝依賴"
  step 3/5 "建置"
  build_binary || build_failed "建置"
  step 4/5 "啟動資料庫並套用 migration"
  NO_MIGRATE=1 "$DB" up
  "$DB" migrate
  load_env
  step 5/5 "啟動服務"
  if running_pid >/dev/null; then cmd_stop; fi
  mv "$BIN.new" "$BIN"
  ensure_admin
  cmd_start
  echo
  log "完成：InfraLens $(version) 執行於 $SERVICE_URL"
  if [[ -n "$ADMIN_CREATED" ]]; then
    log "已建立管理員：$ADMIN_CREATED"
  fi
  log "升級：infra/scripts/infralens.sh upgrade；停止：infra/scripts/infralens.sh shutdown"
}

latest_tag() { git -C "$REPO_DIR" tag -l 'v[0-9]*' --sort=-v:refname | head -n 1; }

cmd_upgrade() {
  # 切換版本會改寫本檔，因此先複製到暫存檔再執行。
  if [[ -z "${INFRALENS_UPGRADE_COPY:-}" ]]; then
    local copy
    copy="$(mktemp "${TMPDIR:-/tmp}/infralens-upgrade.XXXXXX")"
    cp "${BASH_SOURCE[0]}" "$copy"
    INFRALENS_UPGRADE_COPY="$copy" INFRALENS_REPO="$REPO_DIR" exec bash "$copy" upgrade "$@"
  fi
  trap 'rm -f "$INFRALENS_UPGRADE_COPY"' EXIT
  mkdir -p "$RUN_DIR"
  : >"$BUILD_LOG"

  step 1/6 "檢查環境與工作目錄"
  check_prereqs
  load_env
  if [[ -n "$(git -C "$REPO_DIR" status --porcelain --untracked-files=no)" ]]; then
    die "工作目錄有未提交的修改，請先提交或還原後再升級"
  fi

  step 2/6 "取得最新版本"
  git -C "$REPO_DIR" fetch --tags --force origin >>"$BUILD_LOG" 2>&1 || die "無法從 origin 取得 tag"
  local target="${1:-$(latest_tag)}"
  [[ -n "$target" ]] || die "找不到 v 開頭的版本 tag"
  git -C "$REPO_DIR" rev-parse -q --verify "refs/tags/$target^{commit}" >/dev/null || die "找不到 tag $target"
  local previous from
  previous="$(git -C "$REPO_DIR" symbolic-ref -q --short HEAD || git -C "$REPO_DIR" rev-parse HEAD)"
  from="$(version)"
  log "目前 ${from}，升級至 $target"
  git -C "$REPO_DIR" checkout -q --detach "$target"

  step 3/6 "建置新版（舊版服務持續執行）"
  if ! { install_deps && build_binary; }; then
    git -C "$REPO_DIR" checkout -q "$previous"
    rm -f "$BIN.new"
    build_failed "建置 $target" "已切回 ${from}，服務未受影響"
  fi

  # 新版的資料表版本不能比資料庫舊，否則新版無法啟動（不支援降版）。
  NO_MIGRATE=1 "$DB" up >/dev/null
  local applied wanted
  applied="$("$DB" psql owner -X -A -t -c "SELECT coalesce(max(version), '') FROM infralens_meta.schema_migrations" </dev/null | tr -d '[:space:]')"
  wanted="$(basename "$(ls "$INFRA_DIR"/postgres/migrations/*.sql | sort | tail -n 1)" .sql)"
  if [[ "$applied" > "$wanted" ]]; then
    git -C "$REPO_DIR" checkout -q "$previous"
    rm -f "$BIN.new"
    die "資料庫結構 $applied 比 $target 需要的 $wanted 新，不支援降版。已切回 ${from}，服務未受影響"
  fi

  step 4/6 "備份資料庫"
  if [[ "${NO_BACKUP:-}" == 1 ]]; then
    warn "NO_BACKUP=1，略過備份"
  else
    "$DB" backup
  fi

  step 5/6 "套用 migration"
  if ! "$DB" migrate; then
    rm -f "$BIN.new"
    die "migration 失敗，服務仍以 $from 執行。必要時以 infra/scripts/db.sh restore <備份檔> 還原"
  fi

  step 6/6 "以新版重啟服務"
  cmd_stop
  mv "$BIN.new" "$BIN"
  cmd_start
  echo
  log "完成：$from → $(version)，執行於 $SERVICE_URL"
  log "工作目錄停在 tag ${target}（detached HEAD）；開發時請以 git switch 切回分支"
}

# 停止本專案的所有服務：腳本管理的服務、其他方式啟動的 InfraLens（含其提供的前端
# 頁面與 API）、前端建置監看程序，以及資料庫容器。
cmd_shutdown() {
  step 1/3 "停止前端與後端"
  cmd_stop
  local line pid found=0
  while read -r line; do
    [[ -n "$line" ]] || continue
    pid="${line%% *}"
    log "停止 ${line#* }（PID ${pid}）"
    terminate "$pid"
    found=1
  done < <(project_processes)
  (( found )) || log "沒有其他由本專案啟動的前端或後端程序"

  step 2/3 "停止資料庫"
  if [[ -f "$INFRA_DIR/.env" ]]; then
    "$DB" down
  else
    log "尚未建立 infra/.env，略過"
  fi

  step 3/3 "確認"
  local left container
  left="$(project_processes)"
  if [[ -n "$left" ]]; then
    warn "仍有程序未結束："
    echo "$left" >&2
    exit 1
  fi
  if [[ -f "$INFRA_DIR/.env" ]]; then
    load_env
    container="${INFRALENS_DB_CONTAINER:-infralens-db}"
    if docker ps -q --filter "name=^${container}$" | grep -q .; then
      die "資料庫容器 $container 仍在執行"
    fi
    if curl -fsS -m 2 ${CURL_K:+-k} "$PROBE_URL/" >/dev/null 2>&1; then
      warn "$ADDR 仍有程式回應，可能是其他專案目錄啟動的 InfraLens"
    fi
  fi
  log "前端、後端與資料庫皆已停止。資料保存在資料卷，下次以 infra/scripts/infralens.sh start 啟動"
}

cmd_status() {
  local pid
  echo "版本：$(version)"
  if [[ -f "$INFRA_DIR/.env" ]]; then
    load_env
    if pid="$(running_pid)"; then
      if curl -fsS ${CURL_K:+-k} "$PROBE_URL/api/status" >/dev/null 2>&1; then
        echo "服務：執行中（PID ${pid}）$SERVICE_URL"
      else
        echo "服務：程序存在（PID ${pid}）但沒有回應"
      fi
    else
      echo "服務：未執行"
    fi
    local container="${INFRALENS_DB_CONTAINER:-infralens-db}" health
    health="$(docker inspect -f '{{.State.Health.Status}}' "$container" 2>/dev/null | tr -d '[:space:]')" || true
    [[ -n "$health" ]] || health="未執行"
    echo "資料庫：${health}（容器 ${container}）"
  else
    echo "尚未建置，請執行 infra/scripts/infralens.sh bootstrap"
  fi
}

cmd_logs() {
  [[ -f "$LOG_FILE" ]] || die "尚無服務紀錄"
  tail -n 100 -f "$LOG_FILE"
}

usage() {
  cat <<'EOF'
用法：infra/scripts/infralens.sh <指令>

一指令操作
  bootstrap        從頭建置並啟動：檢查環境、安裝依賴、建置、啟動資料庫並套用
                   migration、建立第一個管理員、在背景啟動服務
  upgrade [tag]    取得最新版 tag（或指定 tag）並重建、備份、migration、重啟服務
  shutdown         停止本專案所有服務：腳本啟動的服務、其他方式啟動的 InfraLens
                   （前端頁面與 API 由同一程序提供）、前端建置監看，以及資料庫（資料保留）

日常操作
  start            啟動資料庫與服務
  stop             只停止服務
  restart          重新啟動服務
  status           版本、服務與資料庫狀態
  logs             追蹤服務紀錄（infra/run/infralens.log）

環境變數
  INFRALENS_ADMIN_USER       bootstrap 建立的管理員帳號（預設 admin）
  INFRALENS_ADMIN_PASSWORD   管理員密碼；未設定時隨機產生並存於 infra/run/initial-admin.txt
  NO_BACKUP=1                upgrade 時略過備份
  監聽位址與資料庫設定見 infra/.env（INFRALENS_ADDR，預設 127.0.0.1:8787）
  開放其他電腦連線：在 infra/.env 設定 INFRALENS_TLS_CERT、INFRALENS_TLS_KEY 與
  INFRALENS_PUBLIC_URL，見 docs/installation.md「開放其他電腦連線」
EOF
}

main() {
  local cmd="${1:-help}"; shift || true
  case "$cmd" in
    bootstrap|upgrade|shutdown|start|stop|restart|status|logs) "cmd_$cmd" "$@" ;;
    help|-h|--help) usage ;;
    *) usage; exit 1 ;;
  esac
}

main "$@"
