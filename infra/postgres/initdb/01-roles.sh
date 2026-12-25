#!/usr/bin/env bash
# 只在資料卷為空、第一次初始化時由官方映像檔執行。
# 建立設計文件中的兩個資料庫帳號：
#   infralens_owner：擁有資料表，只在升級資料表（migrate）時使用
#   infralens_app  ：服務執行時使用，權限由 migration 授予
set -euo pipefail

: "${INFRALENS_OWNER_PASSWORD:?未設定 INFRALENS_OWNER_PASSWORD}"
: "${INFRALENS_APP_PASSWORD:?未設定 INFRALENS_APP_PASSWORD}"

psql -v ON_ERROR_STOP=1 \
  --username "$POSTGRES_USER" \
  --dbname "$POSTGRES_DB" \
  -v owner_pw="$INFRALENS_OWNER_PASSWORD" \
  -v app_pw="$INFRALENS_APP_PASSWORD" <<'SQL'
CREATE ROLE infralens_owner LOGIN PASSWORD :'owner_pw';
CREATE ROLE infralens_app   LOGIN PASSWORD :'app_pw';
ALTER ROLE infralens_app SET statement_timeout = '30s';
ALTER ROLE infralens_app SET search_path = public;
ALTER ROLE infralens_owner SET search_path = public;
SQL

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" \
  -v db="$POSTGRES_DB" -f /infralens/shared/database-privileges.sql

echo "infralens: 已建立 infralens_owner 與 infralens_app"
