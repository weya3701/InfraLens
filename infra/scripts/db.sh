#!/usr/bin/env bash
# InfraLens 開發資料庫管理腳本。用法見 `infra/scripts/db.sh help`。
set -euo pipefail

INFRA_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="$INFRA_DIR/.env"
ENV_EXAMPLE="$INFRA_DIR/.env.example"
COMPOSE_FILE="$INFRA_DIR/docker-compose.yml"
BACKUP_DIR="$INFRA_DIR/backups"
SERVICE=db

log() { printf '\033[1;34m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31m錯誤：\033[0m%s\n' "$*" >&2; exit 1; }

random_secret() {
  # 只用英數字，避免 URL 與 shell 跳脫問題
  # （用 openssl 取代 tr|head，避免 pipefail 下 SIGPIPE 讓腳本中止）
  openssl rand -base64 48 | LC_ALL=C tr -dc 'A-Za-z0-9' | cut -c1-32
}

ensure_env() {
  if [[ -f "$ENV_FILE" ]]; then return; fi
  [[ -f "$ENV_EXAMPLE" ]] || die "找不到 $ENV_EXAMPLE"
  log "建立 infra/.env 並產生隨機密碼"
  local su owner app
  su="$(random_secret)"; owner="$(random_secret)"; app="$(random_secret)"
  sed -e "s/^POSTGRES_SUPERUSER_PASSWORD=.*/POSTGRES_SUPERUSER_PASSWORD=$su/" \
      -e "s/^INFRALENS_OWNER_PASSWORD=.*/INFRALENS_OWNER_PASSWORD=$owner/" \
      -e "s/^INFRALENS_APP_PASSWORD=.*/INFRALENS_APP_PASSWORD=$app/" \
      "$ENV_EXAMPLE" >"$ENV_FILE"
  chmod 600 "$ENV_FILE"
}

load_env() {
  ensure_env
  set -a
  # shellcheck disable=SC1090
  source "$ENV_FILE"
  set +a
  POSTGRES_SUPERUSER="${POSTGRES_SUPERUSER:-postgres}"
  POSTGRES_DB="${POSTGRES_DB:-infralens}"
  POSTGRES_PORT="${POSTGRES_PORT:-5432}"
  DB_CONTAINER="${INFRALENS_DB_CONTAINER:-infralens-db}"
}

compose() {
  docker compose --env-file "$ENV_FILE" -f "$COMPOSE_FILE" "$@"
}

require_docker() {
  command -v docker >/dev/null 2>&1 || die "找不到 docker 指令"
  docker info >/dev/null 2>&1 || die "Docker daemon 未啟動，請先開啟 Docker Desktop"
}

wait_healthy() {
  log "等待資料庫就緒"
  local i status
  for i in $(seq 1 60); do
    status="$(docker inspect -f '{{.State.Health.Status}}' "$DB_CONTAINER" 2>/dev/null || echo missing)"
    if [[ "$status" == healthy ]]; then log "資料庫已就緒"; return; fi
    sleep 2
  done
  compose logs --tail 50 "$SERVICE" >&2 || true
  die "資料庫在 120 秒內沒有就緒"
}

# 以指定帳號在容器內執行 psql；密碼經環境變數傳入，不出現在指令列
psql_as() {
  local who="$1"; shift
  local user pw
  case "$who" in
    owner) user=infralens_owner; pw="$INFRALENS_OWNER_PASSWORD" ;;
    app)   user=infralens_app;   pw="$INFRALENS_APP_PASSWORD" ;;
    super) user="$POSTGRES_SUPERUSER"; pw="$POSTGRES_SUPERUSER_PASSWORD" ;;
    *) die "未知帳號：${who}（可用 owner、app、super）" ;;
  esac
  compose exec -T -e PGPASSWORD="$pw" "$SERVICE" \
    psql -h 127.0.0.1 -U "$user" -d "${TARGET_DB:-$POSTGRES_DB}" -v ON_ERROR_STOP=1 "$@"
}

confirm() {
  local prompt="$1"
  if [[ "${YES:-}" == 1 ]]; then return; fi
  read -r -p "$prompt 輸入 yes 繼續：" ans
  [[ "$ans" == yes ]] || die "已取消"
}

cmd_up() {
  require_docker; load_env
  compose up -d "$SERVICE"
  wait_healthy
  # NO_MIGRATE=1 starts the database only (infralens.sh upgrade backs up first).
  [[ "${NO_MIGRATE:-}" == 1 ]] && return
  cmd_migrate
  cmd_url
}

cmd_down() {
  require_docker; load_env
  compose down
}

cmd_status() {
  require_docker; load_env
  compose ps
  echo
  psql_as owner -X -q -c "SELECT version, applied_at FROM infralens_meta.schema_migrations ORDER BY version" \
    2>/dev/null || echo "（尚未執行 migration）"
}

cmd_logs() {
  require_docker; load_env
  compose logs -f --tail 100 "$SERVICE"
}

cmd_psql() {
  require_docker; load_env
  local who="${1:-app}"; shift || true
  local user pw
  case "$who" in
    owner) user=infralens_owner; pw="$INFRALENS_OWNER_PASSWORD" ;;
    app)   user=infralens_app;   pw="$INFRALENS_APP_PASSWORD" ;;
    super) user="$POSTGRES_SUPERUSER"; pw="$POSTGRES_SUPERUSER_PASSWORD" ;;
    *) die "未知帳號：${who}（可用 owner、app、super）" ;;
  esac
  compose exec -e PGPASSWORD="$pw" "$SERVICE" psql -h 127.0.0.1 -U "$user" -d "$POSTGRES_DB" "$@"
}

# 依檔名順序套用 postgres/migrations/*.sql。
# 每個檔案與它的紀錄寫在同一筆交易，失敗時整檔取消。
cmd_migrate() {
  require_docker; load_env
  psql_as owner -X -q <<'SQL'
SET client_min_messages = warning;
CREATE SCHEMA IF NOT EXISTS infralens_meta;
REVOKE ALL ON SCHEMA infralens_meta FROM PUBLIC;
CREATE TABLE IF NOT EXISTS infralens_meta.schema_migrations (
  version text PRIMARY KEY,
  sha256 text NOT NULL,
  applied_at timestamptz NOT NULL DEFAULT now()
);
-- 服務啟動時以 infralens_app 檢查結構版本
GRANT USAGE ON SCHEMA infralens_meta TO infralens_app;
GRANT SELECT ON infralens_meta.schema_migrations TO infralens_app;
SQL
  local applied file version sum recorded count=0
  applied="$(psql_as owner -X -q -A -t -F '|' -c "SELECT version, sha256 FROM infralens_meta.schema_migrations")"
  shopt -s nullglob
  for file in "$INFRA_DIR"/postgres/migrations/*.sql; do
    version="$(basename "$file" .sql)"
    sum="$(shasum -a 256 "$file" | awk '{print $1}')"
    recorded="$(printf '%s\n' "$applied" | awk -F'|' -v v="$version" '$1==v {print $2}')"
    if [[ -n "$recorded" ]]; then
      [[ "$recorded" == "$sum" ]] || die "$version 已套用但檔案內容已變更；請新增 migration 而不要修改舊檔"
      continue
    fi
    log "套用 $version"
    psql_as owner -X -q --single-transaction \
      -f "/infralens/migrations/$version.sql" \
      -c "INSERT INTO infralens_meta.schema_migrations (version, sha256) VALUES ('$version', '$sum')"
    count=$((count + 1))
  done
  if (( count == 0 )); then log "資料表已是最新版本"; else log "已套用 $count 個 migration"; fi
}

cmd_test() {
  require_docker; load_env
  log "執行煙霧測試"
  psql_as super -X -f /infralens/tests/smoke.sql
}

# 建立全新的 infralens_test 資料庫、套用 migration，再執行 Go 測試（含資料庫整合測試）
TEST_DB=infralens_test
test_db_url() {
  echo "postgres://infralens_app:${INFRALENS_APP_PASSWORD}@127.0.0.1:${POSTGRES_PORT}/${TEST_DB}?sslmode=disable"
}

prepare_test_db() {
  compose up -d "$SERVICE" >/dev/null
  wait_healthy
  log "重建測試資料庫 $TEST_DB"
  psql_as super -X -q \
    -c "DROP DATABASE IF EXISTS $TEST_DB WITH (FORCE)" \
    -c "CREATE DATABASE $TEST_DB OWNER infralens_owner"
  TARGET_DB=$TEST_DB psql_as super -X -q -v db="$TEST_DB" -f /infralens/shared/database-privileges.sql
  TARGET_DB=$TEST_DB cmd_migrate
}

cmd_gotest() {
  require_docker; load_env
  prepare_test_db
  log "執行 go test"
  (
    cd "$INFRA_DIR/.."
    INFRALENS_TEST_DATABASE_URL="$(test_db_url)" go test "$@" ./...
  )
}

# 重建 infralens_test 資料庫後，以資料庫模式執行 Playwright（含 tests/database.spec.ts）
cmd_e2e() {
  require_docker; load_env
  prepare_test_db
  local password; password="$(random_secret)"
  log "建立測試管理員 e2e-admin"
  (
    cd "$INFRA_DIR/.."
    [[ -x bin/infralens ]] || die "找不到 bin/infralens，請先 make build"
    INFRALENS_PASSWORD="$password" ./bin/infralens -database-url "$(test_db_url)" -create-admin e2e-admin >/dev/null
  )
  log "執行 Playwright"
  (
    cd "$INFRA_DIR/.."
    INFRALENS_E2E_DATABASE_URL="$(test_db_url)" INFRALENS_E2E_USER=e2e-admin INFRALENS_E2E_PASSWORD="$password" \
      npx playwright test "$@"
  )
}

cmd_url() {
  load_env
  echo
  echo "服務連線字串（infralens_app）："
  echo "  DATABASE_URL=postgres://infralens_app:${INFRALENS_APP_PASSWORD}@127.0.0.1:${POSTGRES_PORT}/${POSTGRES_DB}?sslmode=disable"
}

cmd_backup() {
  require_docker; load_env
  mkdir -p "$BACKUP_DIR"
  local out="$BACKUP_DIR/infralens-$(date -u +%Y%m%dT%H%M%SZ).dump"
  log "備份至 ${out#"$INFRA_DIR"/}"
  compose exec -T -e PGPASSWORD="$INFRALENS_OWNER_PASSWORD" "$SERVICE" \
    pg_dump -h 127.0.0.1 -U infralens_owner -d "$POSTGRES_DB" -Fc >"$out"
  chmod 600 "$out"
  log "完成（$(du -h "$out" | awk '{print $1}')）"
}

cmd_restore() {
  require_docker; load_env
  local file="${1:-}"
  [[ -n "$file" && -f "$file" ]] || die "用法：db.sh restore <備份檔>"
  confirm "將以 $file 覆蓋資料庫 $POSTGRES_DB 的所有資料。"
  log "還原 $file"
  # 以擁有者重建：先刪除後重建物件，凍版觸發器只攔 UPDATE/DELETE/TRUNCATE，不影響 DROP
  compose exec -T -e PGPASSWORD="$INFRALENS_OWNER_PASSWORD" "$SERVICE" \
    pg_restore -h 127.0.0.1 -U infralens_owner -d "$POSTGRES_DB" --clean --if-exists --no-owner \
    --role=infralens_owner --exit-on-error <"$file"
  log "還原完成"
}

cmd_reset() {
  require_docker; load_env
  confirm "將刪除容器與資料卷 ${INFRALENS_DB_VOLUME:-infralens-pgdata}，所有資料都會消失。"
  compose down -v
  cmd_up
}

usage() {
  cat <<'EOF'
用法：infra/scripts/db.sh <指令> [參數]

  up                 啟動資料庫，等待就緒並套用 migration（第一次會建立 infra/.env）
  down               停止並移除容器（保留資料卷）
  status             顯示容器狀態與已套用的 migration
  logs               追蹤資料庫日誌
  psql [app|owner|super]  開啟互動式 psql（預設 app）
  migrate            套用 postgres/migrations 中尚未執行的 SQL
  test               執行煙霧測試（交易內執行並回滾）
  gotest [參數]      重建 infralens_test 資料庫並執行 go test（參數轉給 go test）
  e2e [參數]         重建 infralens_test 資料庫並以資料庫模式執行 Playwright（需先 make build）
  url                顯示服務用的 DATABASE_URL
  backup             以 pg_dump 備份至 infra/backups/
  restore <檔案>     以備份檔覆蓋資料庫
  reset              刪除資料卷後重新建立（需確認；YES=1 可略過）
EOF
}

main() {
  local cmd="${1:-help}"; shift || true
  case "$cmd" in
    up|down|status|logs|psql|migrate|test|gotest|e2e|url|backup|restore|reset) "cmd_$cmd" "$@" ;;
    help|-h|--help) usage ;;
    *) usage; exit 1 ;;
  esac
}

main "$@"
