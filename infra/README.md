# infra：InfraLens 資料庫

以 Docker 建置開發用 PostgreSQL 18，依「InfraLens 資料庫層設計」文件的方案 A（管理資訊放關聯表，機台內容以整份 JSONB 快照保存）。

目前只建好資料庫與資料表，Go 服務尚未連線。未設定 `DATABASE_URL` 時，InfraLens 維持現有的離線 YAML 模式。

## 需求

- Docker Desktop（或 Docker Engine）與 Docker Compose v2
- macOS 或 Linux 的 bash、openssl、shasum

## 快速開始

```sh
infra/scripts/db.sh up     # 啟動、等待就緒、套用 migration，並印出 DATABASE_URL
infra/scripts/db.sh test   # 煙霧測試：草稿儲存、上線、跨機台引用與凍版保護
```

第一次執行會由 `.env.example` 建立 `infra/.env`，並產生三組隨機密碼。這個檔案已列入 `.gitignore`。

也可以用 Makefile：`make db-up`、`make db-test`、`make db-psql`、`make db-down`。

## 指令

| 指令 | 說明 |
| --- | --- |
| `up` | 啟動資料庫，等待健康檢查通過，再套用 migration |
| `down` | 停止並移除容器，保留資料卷 |
| `status` | 顯示容器狀態與已套用的 migration |
| `logs` | 追蹤資料庫日誌 |
| `psql [app\|owner\|super]` | 開啟互動式 psql，預設使用服務帳號 |
| `migrate` | 套用 `postgres/migrations` 中尚未執行的 SQL |
| `test` | 執行 `postgres/tests/smoke.sql`，全部在交易內執行後回滾 |
| `url` | 顯示服務用的 `DATABASE_URL` |
| `backup` | 以 `pg_dump -Fc` 備份至 `infra/backups/` |
| `restore <檔案>` | 以備份檔覆蓋資料庫，需輸入 yes 確認 |
| `reset` | 刪除資料卷並重建，需輸入 yes 確認 |

需要確認的指令可以加上 `YES=1` 略過，例如 `YES=1 infra/scripts/db.sh reset`。

## 目錄

```
infra/
├── docker-compose.yml          # PostgreSQL 服務，只綁定 127.0.0.1
├── .env.example                # 映像檔版本、埠號與帳號密碼範本
├── postgres/
│   ├── postgresql.conf         # 開發環境設定（UTC、SCRAM、鎖等待逾時、慢查詢日誌）
│   ├── initdb/01-roles.sh      # 第一次初始化時建立 infralens_owner、infralens_app
│   ├── migrations/             # 依檔名順序套用的資料表定義
│   └── tests/smoke.sql         # 煙霧測試
└── scripts/db.sh               # 建置、啟動、升級、備份與還原
```

## 資料庫帳號

| 帳號 | 用途 |
| --- | --- |
| `postgres` | 超級使用者，只用於初始化、維運與煙霧測試 |
| `infralens_owner` | 擁有資料庫、schema 與資料表，只在 migrate 時使用 |
| `infralens_app` | 服務執行時使用，權限依設計文件附錄授予 |

`infralens_app` 不能修改或刪除 `revisions`、`revision_items`、`activations`、`audit_log`。這四張表另有觸發器，連資料表擁有者的 UPDATE、DELETE 與 TRUNCATE 也會拒絕。設計文件附錄沒有 TRUNCATE 觸發器，這裡另外補上。

`initdb/` 只在資料卷為空時執行。更改 `.env` 裡的密碼不會改到已建立的帳號，請用 `psql super` 執行 `ALTER ROLE`，或在不需要資料時執行 `reset`。

## Migration

- 檔名格式為 `NNNN_說明.sql`，依字母順序套用，每個檔案在一筆交易內完成。
- 已套用的版本與檔案 SHA-256 記錄在 `infralens_meta.schema_migrations`。修改已套用的檔案時，`migrate` 會拒絕執行，請新增檔案。
- 設計文件預計日後改用 tern，並把 SQL 內嵌在執行檔，由 `infralens migrate` 執行。屆時這些檔案可直接搬移沿用。

## 注意事項

- PostgreSQL 18 的官方映像檔把資料放在 `/var/lib/postgresql/18/docker`，資料卷 `infralens-pgdata` 掛在 `/var/lib/postgresql`。
- 這裡的設定只供開發使用。正式環境還需要 TLS、WAL 封存（持續備份）、異地加密備份與監控，見設計文件的「權限、管理與維運」。
- 備份檔含客戶資料，`infra/backups/` 已列入 `.gitignore`。
