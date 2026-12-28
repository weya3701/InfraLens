# infra：InfraLens 資料庫

以 Docker 建置開發用 PostgreSQL 18，依「InfraLens 資料庫層設計」文件的方案 A（管理資訊放關聯表，機台內容以整份 JSONB 快照保存）。

Go 服務設定 `DATABASE_URL` 後會連線並提供 `/api/*`，介面也會切換為可儲存草稿的資料庫模式；未設定時維持現有的離線 YAML 模式。

## 需求

- Docker Desktop（或 Docker Engine）與 Docker Compose v2
- macOS 或 Linux 的 bash、openssl、shasum

## 一指令操作

`infra/scripts/infralens.sh bootstrap | upgrade | shutdown` 分別負責從頭建置啟動、升級到最新 tag，以及停止服務與資料庫。詳見 [docs/installation.md](../docs/installation.md#快速開始一指令操作)。

同一台主機要執行多套環境時，可在 `infra/.env` 設定 `INFRALENS_PROJECT`、`INFRALENS_DB_CONTAINER`、`INFRALENS_DB_VOLUME`、`POSTGRES_PORT` 與 `INFRALENS_ADDR`，避免容器、資料卷與連接埠衝突。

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
| `gotest [參數]` | 重建 `infralens_test` 資料庫、套用 migration，再執行 `go test ./...`（含資料庫整合測試） |
| `e2e [參數]` | 重建 `infralens_test` 資料庫並建立測試管理員後，以資料庫模式執行 Playwright（含 `tests/database.spec.ts`），需先 `make build` |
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
│   ├── migrations/             # 依檔名順序套用的資料表定義（Go 程式也會內嵌，用來檢查版本）
│   ├── shared/                 # initdb 與測試資料庫共用的權限設定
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

## Go 服務連線

```sh
infra/scripts/db.sh up                      # 最後一行印出 DATABASE_URL
make build
DATABASE_URL='postgres://infralens_app:…@127.0.0.1:5432/infralens?sslmode=disable' ./bin/infralens
```

- 也可用 `-database-url` 參數。啟動時以 `infralens_app` 連線，並比對 `infralens_meta.schema_migrations` 的最新版本與程式內嵌的 migration。資料庫落後時拒絕啟動並提示執行 `migrate`；服務不會自動升級資料表。
- 資料庫模式必須登入，詳見下方「登入與權限」。預設只接受 loopback 位址；開放其他電腦連線須以 `-tls-cert`、`-tls-key`、`-public-url` 直接提供 HTTPS，或放在反向代理後面並設定 `-public-url`，見 [docs/installation.md](../docs/installation.md) 4.6。
- SQL 與交易集中在 `internal/store`，`internal/model` 維持純驗證。寫入前會以 `model.Analyze` 驗證文件，並以資料表的客戶名稱與機台代號覆寫文件中的 `machine.customer`、`machine.id`。

### 登入與權限

第一次使用前，以資料庫連線字串建立管理員帳號（會提示輸入兩次密碼；腳本可改用環境變數 `INFRALENS_PASSWORD`）：

```sh
DATABASE_URL='postgres://infralens_app:…@127.0.0.1:5432/infralens?sslmode=disable' ./bin/infralens -create-admin admin
```

登入後，管理員可從頂端盾牌圖示開啟「系統管理」建立帳號、停用帳號、重設密碼，並在「客戶成員」指派角色。

| 角色 | 檢視與匯出 | 編輯草稿、匯入 | 下單凍版、上線 | 管理客戶、機台與成員 |
| --- | --- | --- | --- | --- |
| 檢視者 viewer | 可 | 否 | 否 | 否 |
| 編輯者 editor | 可 | 可 | 否 | 否 |
| 核准者 approver | 可 | 可 | 可 | 否 |
| 系統管理員 | 可 | 可 | 可 | 可 |

- 前三種角色依客戶授權（`memberships`），系統管理員可存取所有客戶。權限檢查在 `internal/store` 執行，介面只隱藏無權限的按鈕。
- 不是成員的客戶，其機台、草稿與版本一律回傳 404，無法推知是否存在；是成員但角色不足回傳 403。
- 密碼以 argon2id 雜湊保存，至少 10 個字元。登入失敗不區分帳號不存在、密碼錯誤或帳號停用；同一帳號連續失敗 5 次會鎖定 1 分鐘。
- 工作階段以 HttpOnly、SameSite=Strict 的 Cookie 保存，資料庫只存權杖的 SHA-256。閒置 12 小時或登入滿 7 天後須重新登入。逾時時畫面會要求重新登入，未儲存的修改保留。
- 停用帳號或重設密碼會立即登出該帳號的所有工作階段；使用者自行變更密碼時，只保留目前的登入。管理員不能停用自己或取消自己的管理員權限。
- 登入、帳號與成員異動都寫入稽核紀錄。

### 介面

- 登入後先顯示「機台清單」（之後可從頂端按鈕再開啟），列出有權限的機台、線上版本、草稿數與自己的角色。每列的按鈕：有開啟中的草稿時「開啟草稿」（開啟最近儲存的一份）；沒有草稿時，編輯者以上「編輯」（由線上版建立新草稿），檢視者「檢視」線上版。展開列可查看所有草稿與版本紀錄。
- 管理員按頂端「新增機台」並套用後，會登錄機台並以該文件建立第一份草稿（同一筆交易），同客戶同代號已存在時保留編輯視窗並提示。也可在機台清單下方「以目前文件登錄新機台」，把開啟的 YAML 登錄為新機台。非管理員的「新增機台」只建立此分頁內的規劃稿。
- 開啟草稿後，頂端顯示草稿名稱與儲存次數，並出現「儲存草稿」。網址帶 `#draft=<ID>`，重新整理仍會回到該草稿。
- 儲存時若他人已先儲存，會列出對方的儲存者與時間，可選擇「載入對方版本」（捨棄自己的修改）、「以我的版本覆蓋」或先下載自己的 YAML。逐物件自動合併尚未實作。
- 伺服器驗證失敗時顯示問題清單，畫面保留使用者的修改。
- 開啟 YAML、載入範例或新增機台會脫離目前草稿，回到離線編輯。

### 下單凍版與分批上線

依設計文件的版本流程：編輯草稿 → 下單凍版 → 安裝 → 上線 → 下一批。

1. **下單**：選擇規劃中的機櫃與設備並填訂單編號。系統寫入不可修改的下單基準版本（`revisions.kind = order`），選取項目改為「已下單」，草稿新增一次儲存。
2. **安裝**：在草稿把設備改為「已到貨」「已安裝」，補上機位、型號與序號。資料庫模式下，「已下單」與「已上線」只能由對應操作設定；已上線的項目不能退回或刪除。
3. **上線**：選擇本批已安裝的項目並填寫核對人、含時區的核對時間與依據。對話框會即時試算檢查，並列出與下單基準的差異。上線在同一筆交易內完成：鎖定機台與草稿、確認草稿來源仍是目前線上版、執行檢查、寫入線上版本、項目與核對紀錄、切換線上版本、關閉草稿並寫入稽核紀錄；任一步失敗全部取消。
4. **下一批**：上線後可直接建立下一批草稿（由新的線上版複製）。全部機櫃與設備上線後，文件才標為「已核對現況」並帶入最後一批的核對資料。

上線檢查：本批項目須為已安裝；設備須有機位、型號與序號；所在機櫃須已上線或在本批內；已上線設備的前置安裝不可位於未上線設備；有部署循環時不能下單或上線。接線或服務呼叫連到未上線設備、已上線設備缺少型號或序號只會提醒。

**退回規劃與刪除**：已上線的機台不能刪除，須先由核准者「退回規劃」（填寫原因，寫入稽核 `machine.unpublish`）清除線上版本；版本紀錄保留，退回前開啟的草稿不能再上線。尚無線上版的機台可由管理員刪除，實際上是設定 `machines.archived_at` 封存，並寫入稽核 `machine.delete`；刪除後同客戶同代號可重新登錄。

**發佈凍版**：核准者把草稿凍結為發佈版本（`revisions.kind = release`，發佈單號存於 `order_ref`），作為軟體部署基準給 Deploy pipeline 讀取。不改變狀態、不切換線上版本、不關閉草稿，草稿新增一次儲存；有部署循環或沒有軟體安裝時不能發佈。稽核動作 `release.freeze`。

草稿建立後若線上版已被其他草稿更新，上線會回傳 409，須由目前線上版重新建立草稿；逐物件合併尚未實作。

**中央部署資源目錄**（`catalog_items`）：儲存庫與部署資源由管理員集中維護。機台文件的部署標籤只列出資源 ID，文件中的 `repositories`、`artifacts` 是快照：讀取或儲存草稿時依目錄重新帶入，標籤引用的資源已從目錄刪除時會自動移除；下單與上線時快照隨版本凍結。以文件建立草稿或登錄機台時，文件內的資源會併入目錄（內容相同視為同一項）；4.4 以前格式的草稿第一次讀取時同樣轉換。

**自訂設備類別**（`device_kinds`）：內建類別以外的設備類別由管理員維護，每個類別指定基礎類型。機台文件的 `deviceKinds` 保存用到的類別定義：讀取或儲存草稿時以資料表的最新定義取代，類別已刪除時保留文件中的定義；下單與上線時隨版本凍結。

讀取版本時會以正規化 JSON 重新計算 SHA-256 並與 `revisions.sha256` 比對，不符時拒絕讀取。資料庫內較舊格式的草稿與版本不改寫，讀取時才轉換為目前格式。

### API

服務啟動後開啟 `/api/docs`（例如 <http://127.0.0.1:8787/api/docs>）即可瀏覽 API 文件，不需登入，離線與資料庫模式都可用；Swagger UI 打包在執行檔內，不連外部網站。「Try it out」直接呼叫本服務：工作階段 API 使用瀏覽器目前的登入狀態並自動帶 `X-InfraLens` 標頭，`/api/v1` 請按「Authorize」輸入 API 權杖（只保存在該分頁）。規格原檔為 [docs/openapi.yaml](../docs/openapi.yaml)（服務也提供 `/api/openapi.yaml`），可匯入 Postman 或程式碼產生器；`go test` 會檢查規格與實際註冊的路由一致。

`/api/status` 與 `/api/login` 以外的端點都須登入（否則回傳 401）。所有寫入請求須帶 `X-InfraLens: 1` 標頭，主體上限 4 MiB。

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/status` | `{"database": true/false}`，離線模式也可呼叫 |
| `POST /api/login` | `{"username","password"}` 登入並設定工作階段 Cookie；錯誤回傳 400，連續失敗回傳 429 |
| `POST /api/logout` | 登出 |
| `GET /api/me` | 目前登入的使用者；未登入回傳 401 |
| `POST /api/me/password` | `{"current","next"}` 變更自己的密碼 |
| `GET/POST /api/users`、`PATCH /api/users/{id}` | 管理員：列出、建立帳號；修改顯示名稱、管理員權限、停用或重設密碼 |
| `GET /api/customers`、`GET /api/customers/{id}/members` | 管理員：客戶與成員清單 |
| `PUT/DELETE /api/customers/{id}/members/{userId}` | 管理員：`{"role"}` 指派或移除成員 |
| `GET /api/machines` | 機台清單，含線上版本與開啟中的草稿數 |
| `POST /api/machines` | 管理員：`{"customer","code","doc"?,"title"?}` 建立機台，客戶不存在時一併建立；附 `doc` 時同一筆交易建立第一份草稿並於回應的 `draft` 傳回；重複回傳 409 |
| `GET /api/machines/{id}` | 機台、開啟中的草稿與版本紀錄 |
| `DELETE /api/machines/{id}` | 管理員：刪除尚無線上版的機台（封存，開啟中的草稿一併關閉）；已上線回傳 409 |
| `POST /api/machines/{id}/unpublish` | 核准者：`{"reason"}` 退回規劃，清除線上版本（版本紀錄保留）；未上線回傳 409 |
| `POST /api/machines/{id}/drafts` | `{"title","doc"?}` 建立草稿；未給 `doc` 時從線上版本複製，沒有線上版本則回傳 400 |
| `GET /api/drafts/{id}` | 草稿最新一次儲存的內容與 `saveNo` |
| `PUT /api/drafts/{id}` | `{"saveNo","doc"}` 儲存。序號不是最新回傳 409 與 `current`（他人最新內容）；驗證失敗回傳 422 與 `report`。兩者都不寫入 |
| `POST /api/drafts/{id}/order` | `{"saveNo","orderRef","items","dryRun"}` 下單凍版。`dryRun` 只回傳 `issues`；正式執行回傳 201 與新的 `draft`、`revision`；未通過檢查回傳 422 |
| `POST /api/drafts/{id}/activate` | `{"saveNo","items","verifiedBy","verifiedAt","evidence","dryRun"}` 上線。回傳 `issues` 與 `changes`（與下單基準的差異）；正式執行另回傳 `revision`、`machine`。草稿來源已過期回傳 409 |
| `POST /api/drafts/{id}/release` | 核准者：`{"saveNo","releaseRef","dryRun"}` 發佈凍版。`dryRun` 只回傳 `issues`（含提醒）；正式執行回傳 201 與新的 `draft`、`revision`；未通過檢查回傳 422 |
| `GET /api/revisions/{id}` | 讀取凍結版本（含校驗碼檢查） |
| `GET /api/tokens` | 管理員：API 權杖清單（不含權杖本身） |
| `POST /api/tokens` | 管理員：`{"name","customerId"?,"expiresAt"?}` 建立權杖；`customerId` 省略為所有客戶，`expiresAt` 為含時區的 RFC 3339。回傳 201 與 `token`、`secret`（只此一次） |
| `DELETE /api/tokens/{id}` | 管理員：撤銷權杖，立即失效 |
| `GET /api/catalog` | 中央部署資源目錄：`repositories`、`artifacts` 與各資源的 `sources`；登入即可讀取 |
| `PUT /api/catalog/{kind}/{id}` | 管理員：`kind` 為 `repositories` 或 `artifacts`，主體為該項欄位，建立或取代；驗證失敗回傳 422，ID 已被另一類使用回傳 409 |
| `DELETE /api/catalog/{kind}/{id}` | 管理員：刪除目錄項目；仍有部署資源使用的儲存庫回傳 409 |
| `GET /api/device-kinds` | 自訂設備類別清單（不含內建類別）；登入即可讀取 |
| `PUT /api/device-kinds/{id}` | 管理員：`{"name","base"}` 建立或修改自訂類別，`base` 為 `server`、`switch`、`firewall` 或 `equipment` |
| `DELETE /api/device-kinds/{id}` | 管理員：刪除自訂類別；已使用的文件保留快照中的定義 |

離線模式下，`/api/status`、`/api/docs` 與 `/api/openapi.yaml` 以外的端點回傳 503。

### API v1（部署對接）

給 Deploy pipeline 與外部服務使用，全部唯讀。以 `Authorization: Bearer <權杖>` 驗證（不接受工作階段 Cookie，也不需要 `X-InfraLens` 標頭）；權杖由管理員在「系統管理 → API 權杖」建立，可限定一位客戶，範圍外的機台與版本一律回傳 404。缺少或無效的權杖回傳 401。

| 方法與路徑 | 說明 |
| --- | --- |
| `GET /api/v1/machines?customer=` | 權杖可讀的機台：`id`、`customer`、`code`、`liveRevisionId`、`liveRevisionNo` |
| `GET /api/v1/machines/by-code/{customer}/{code}` | 以客戶名稱與機台代號查詢（名稱須 URL 編碼） |
| `GET /api/v1/machines/{id}` | 單一機台 |
| `GET /api/v1/machines/{id}/revisions?kind=` | 版本清單，新到舊；`kind` 為 `order`、`release` 或 `live`。`ref` 為訂單或發佈單號 |
| `GET /api/v1/revisions/{id}` | 版本中繼資料（含 `sha256`）與文件；`?format=yaml` 只回傳 YAML 文件 |
| `GET /api/v1/revisions/{id}/plan` | 部署計畫：`stages`（分層，同層可平行）、`software`（版本、執行環境、所在設備、前置、啟用功能、需要的部署資源與拉取參照 `ref`、服務端點與其呼叫對象、可直接使用的健康檢查 `url`）、`cycles`、`blocked`、`warnings`。`?device=` 只列該設備；`?strict=true` 在有部署循環或資源未鎖定 digest 時回傳 422 與 `issues` |
| `GET /api/v1/revisions/{id}/hosts` | 主機清單：設備規格、狀態、所有位址（網段、區域、CIDR、閘道、VLAN）與其上的軟體；`?format=ansible` 輸出 Ansible YAML inventory（群組 `kind_<類別>`、`software_<軟體>`，`ansible_host` 取第一個位址） |

版本內容不會變動，`/api/v1/revisions/*` 回傳 `ETag`；帶 `If-None-Match` 且相同時回傳 304。

```sh
TOKEN=ilk_...   # 存在 CI 的機密變數
BASE=https://infralens.example.com
M=$(curl -fsS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/machines/by-code/ACME/M01" | jq -r .id)
R=$(curl -fsS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/machines/$M/revisions?kind=release" | jq -r '.revisions[0].id')
curl -fsS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/revisions/$R/plan?strict=true" > plan.json
curl -fsS -H "Authorization: Bearer $TOKEN" "$BASE/api/v1/revisions/$R/hosts?format=ansible" > inventory.yml
```

## 注意事項

- PostgreSQL 18 的官方映像檔把資料放在 `/var/lib/postgresql/18/docker`，資料卷 `infralens-pgdata` 掛在 `/var/lib/postgresql`。
- 這裡的資料庫設定只供開發使用。正式環境還需要 WAL 封存（持續備份）、異地加密備份與監控，見設計文件的「權限、管理與維運」；服務端的 TLS 見上方說明。
- 備份檔含客戶資料，`infra/backups/` 已列入 `.gitignore`。
