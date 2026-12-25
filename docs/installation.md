# 安裝、建置與啟動

本文件說明 InfraLens 執行所需的環境、從原始碼建置的步驟，以及兩種啟動方式：

| 模式       | 用途                                       | 需要資料庫          | 需要登入 |
| ---------- | ------------------------------------------ | ------------------- | -------- |
| 離線模式   | 單人在本機編輯一份 YAML，下載保存          | 否                  | 否       |
| 資料庫模式 | 多人共用機台資料、草稿、下單凍版與分批上線 | 是（PostgreSQL 18） | 是       |

兩種模式使用同一個執行檔。啟動時有設定 `DATABASE_URL`（或 `-database-url`）就進入資料庫模式，否則為離線模式。

## 快速開始：一指令操作

在符合下方「系統需求」的主機上，取得原始碼後於專案根目錄執行：

| 需求                               | 指令                                   | 等同             |
| ---------------------------------- | -------------------------------------- | ---------------- |
| 從頭建置並啟動                     | `infra/scripts/infralens.sh bootstrap` | `make bootstrap` |
| 更新到最新版 tag 並重啟            | `infra/scripts/infralens.sh upgrade`   | `make upgrade`   |
| 停止所有服務（前端、後端與資料庫） | `infra/scripts/infralens.sh shutdown`  | `make shutdown`  |

**bootstrap** 依序執行：

1. 檢查 Git、Docker（含 Compose v2）、Go 1.25 以上、Node.js、npm、openssl、shasum、curl，以及 Docker 是否已啟動。
2. 安裝依賴。`package-lock.json` 未變更時略過 `npm ci`。
3. 建置前端與執行檔。
4. 啟動資料庫並套用 migration。第一次會建立 `infra/.env` 並產生資料庫密碼。
5. 沒有管理員時建立管理員 `admin`，在背景啟動服務，並印出網址。

管理員密碼可用 `INFRALENS_ADMIN_PASSWORD` 指定（帳號用 `INFRALENS_ADMIN_USER`）。未指定時會隨機產生，印在畫面上並存於 `infra/run/initial-admin.txt`（僅擁有者可讀）；登入並變更密碼後請刪除此檔。重複執行 bootstrap 不會重建資料或管理員，只會重新建置並重啟服務。

**upgrade** 依序執行：

1. 確認工作目錄沒有未提交的修改。
2. 從 `origin` 取得 tag，選出最新的 `v*` 版本；也可指定版本，例如 `infralens.sh upgrade v1.2.0` 或 `make upgrade TAG=v1.2.0`。
3. 切換到該 tag 並建置新版。建置期間舊版服務持續執行；建置失敗時自動切回原版本。
4. 檢查新版需要的資料表版本，資料庫較新時拒絕降版並切回原版本。
5. 以 `pg_dump` 備份資料庫至 `infra/backups/`（`NO_BACKUP=1` 可略過）。
6. 套用 migration。失敗時服務仍以舊版執行，可用備份還原。
7. 停止舊版、替換執行檔並啟動新版，確認服務回應後完成。

升級後工作目錄停在該 tag（detached HEAD），開發時請以 `git switch` 切回分支。

**shutdown** 停止本專案的所有服務，最後確認沒有遺留：

1. 由腳本啟動的服務。前端頁面與 API 由同一個 `bin/infralens` 程序提供，停止後兩者都不再回應。
2. 以其他方式從本專案啟動的 InfraLens，例如手動執行的 `./bin/infralens`，或測試工具啟動的服務。
3. 在本專案目錄執行的 `esbuild` 前端建置監看程序。
4. 資料庫容器。

程序會先收到 SIGTERM，完成處理中的請求後結束，15 秒內未結束才強制停止。資料保存在 Docker 資料卷，之後以 `infralens.sh start` 啟動。其他目錄（例如另一份 clone）啟動的 InfraLens 不受影響。

其他指令：

| 指令      | 說明                   |
| --------- | ---------------------- |
| `start`   | 啟動資料庫與服務       |
| `stop`    | 只停止服務             |
| `restart` | 重新啟動服務           |
| `status`  | 版本、服務與資料庫狀態 |
| `logs`    | 追蹤服務紀錄           |

服務在背景執行，程序編號與紀錄存放在 `infra/run/`（`infralens.pid`、`infralens.log`、`build.log`），此目錄已列入 `.gitignore`。監聽位址由 `infra/.env` 的 `INFRALENS_ADDR` 設定，預設 `127.0.0.1:8787`。

以下各節說明手動建置與啟動的細節。

## 1. 系統需求

### 執行環境

| 項目       | 需求                                                                           | 說明                                                                  |
| ---------- | ------------------------------------------------------------------------------ | --------------------------------------------------------------------- |
| 作業系統   | macOS（Apple Silicon 或 Intel）、Linux                                         | Windows 可執行離線模式；資料庫腳本需要 bash，請在 WSL 2 內操作        |
| 瀏覽器     | 桌面版 Chrome、Edge、Firefox 或 Safari 的近期版本                              | 不支援手機版面                                                        |
| 網路       | 預設只需本機連線                                                               | 預設只接受 `127.0.0.1`；開放其他電腦連線見 4.6，執行期間不需要外網    |
| Docker     | Docker Desktop 或 Docker Engine，含 Docker Compose v2（`docker compose` 指令） | 只有資料庫模式需要                                                    |
| 命令列工具 | bash、openssl、shasum                                                          | macOS 內建；Linux 請確認已安裝 `openssl` 與提供 `shasum` 的 perl 套件 |
| 連接埠     | 資料庫預設 `5432`；InfraLens 預設隨機埠，可用 `-addr` 指定                     | 資料庫只綁定 `127.0.0.1`；InfraLens 未設定 TLS 時同樣不對外開放       |

資料庫由 `infra/docker-compose.yml` 啟動官方 `postgres:18.7` 映像檔，資料保存在 Docker 資料卷 `infralens-pgdata`。

### 建置環境（從原始碼建置時才需要）

| 工具    | 版本      |
| ------- | --------- |
| Go      | 1.25 以上 |
| Node.js | 24        |
| npm     | 11        |

第一次安裝依賴需要能連到 npm 與 Go 的套件來源。前端產物會內嵌進執行檔，建置完成後執行期間不再需要 Node.js 或 Go。

## 2. 建置

在專案根目錄執行：

```sh
npm ci            # 安裝前端依賴（第一次或 package-lock.json 變更後）
make build        # 建置前端並編譯 bin/infralens
```

`make build` 等同於：

```sh
npm run build                              # 型別檢查並輸出 dist/app.js、dist/app.css
go build -trimpath -o bin/infralens .      # 內嵌前端與範例，輸出單一執行檔
```

Windows 原生環境請指定輸出檔名 `bin/infralens.exe`。要替其他平台建置時，先在本機執行 `npm run build`，再以 `GOOS`、`GOARCH` 交叉編譯，例如：

```sh
GOOS=linux GOARCH=amd64 go build -trimpath -o bin/infralens-linux-amd64 .
```

### 驗證建置

```sh
make test                  # go vet 與單元測試（不需要資料庫）
infra/scripts/db.sh gotest # 含資料庫整合測試，會建立獨立的 infralens_test 資料庫
```

## 3. 啟動：離線模式

```sh
./bin/infralens
```

程式在 `127.0.0.1` 的隨機埠啟動，並嘗試開啟預設瀏覽器，終端機會印出網址：

```
InfraLens 1.2.0 http://127.0.0.1:53712
資料庫：未設定，使用離線模式
```

離線模式的操作方式見專案根目錄的 [README](../README.md)。資料只存在瀏覽器分頁，請記得下載 YAML 保存。

## 4. 啟動：資料庫模式

### 4.1 第一次設定

```sh
# 1. 啟動資料庫。第一次執行會建立 infra/.env 並產生三組隨機密碼，
#    接著等待資料庫就緒、套用資料表 migration，最後印出 DATABASE_URL。
infra/scripts/db.sh up

# 2. 確認資料庫運作正常（建立測試資料後全部回滾，不留下資料）
infra/scripts/db.sh test

# 3. 建置程式
make build

# 4. 取得連線字串並建立第一個系統管理員（提示輸入兩次密碼，不會顯示在畫面上）
export $(infra/scripts/db.sh url | grep -o 'DATABASE_URL=.*')
./bin/infralens -create-admin admin
```

`infra/.env` 內含資料庫密碼，已列入 `.gitignore`，請勿提交或分享。密碼規則與帳號格式見 [管理者手冊](admin-guide.md#帳號規則)。

需要以腳本建立管理員時，可改用環境變數提供密碼：

```sh
INFRALENS_PASSWORD='至少十個字元的密碼' ./bin/infralens -create-admin admin
```

### 4.2 啟動服務

```sh
export $(infra/scripts/db.sh url | grep -o 'DATABASE_URL=.*')
./bin/infralens -no-open -addr 127.0.0.1:8787
```

看到下列訊息代表已連上資料庫：

```
InfraLens 1.2.0 http://127.0.0.1:8787
資料庫：已連線，結構版本 0004_resource_catalog
```

在同一台電腦以瀏覽器開啟 <http://127.0.0.1:8787>，以管理員帳號登入。

### 4.3 啟動參數

| 參數                   | 預設                    | 說明                                                                                |
| ---------------------- | ----------------------- | ----------------------------------------------------------------------------------- |
| `-addr`                | `127.0.0.1:0`           | IPv4 監聽位址，`:0` 代表隨機埠。非 loopback 位址須同時設定下面三項，見 4.6          |
| `-tls-cert`            | `INFRALENS_TLS_CERT`    | TLS 憑證鏈（PEM）。設定後改以 HTTPS 提供服務                                        |
| `-tls-key`             | `INFRALENS_TLS_KEY`     | TLS 私鑰（PEM），須與 `-tls-cert` 同時設定                                          |
| `-public-url`          | `INFRALENS_PUBLIC_URL`  | 使用者開啟的 `https://` 網址（直接或經反向代理）。須搭配資料庫模式                  |
| `-no-open`             | 關閉                    | 不自動開啟瀏覽器。監聽非 loopback 位址時一律不開啟                                  |
| `-database-url`        | 環境變數 `DATABASE_URL` | PostgreSQL 連線字串（使用 `infralens_app` 帳號）。空白時為離線模式                  |
| `-create-admin <帳號>` | —                       | 建立系統管理員後結束，不啟動服務。密碼取自 `INFRALENS_PASSWORD`，未設定時互動式輸入 |

### 4.4 日常啟動與停止

| 動作           | 指令                                                         |
| -------------- | ------------------------------------------------------------ |
| 啟動資料庫     | `infra/scripts/db.sh up`（已建立時只會啟動並檢查 migration） |
| 啟動 InfraLens | 見 4.2                                                       |
| 停止 InfraLens | 在終端機按 Ctrl+C。停止前請先在畫面上「儲存草稿」            |
| 停止資料庫     | `infra/scripts/db.sh down`（保留資料卷，下次 `up` 資料仍在） |
| 查看資料庫狀態 | `infra/scripts/db.sh status`                                 |
| 查看資料庫日誌 | `infra/scripts/db.sh logs`                                   |

也可以使用 Makefile 的對應目標：`make db-up`、`make db-down`、`make db-status`、`make db-test`。

### 4.5 升級版本

取得新版程式碼後：

```sh
infra/scripts/db.sh backup     # 先備份
infra/scripts/db.sh migrate    # 套用新的資料表 migration
make build
```

服務啟動時會比對資料庫結構版本與程式需要的版本，不會自動升級資料表。版本不符時會拒絕啟動並提示原因。

### 4.6 開放其他電腦連線

預設只有執行服務的那台電腦能使用。要讓其他人以瀏覽器連線，必須使用 HTTPS：登入密碼與工作階段 Cookie 不會以純 HTTP 傳到網路上。程式會拒絕「監聽非本機位址但未設定 TLS」的組合，沒有略過的選項。離線模式沒有登入與權限，只供本機使用。

先準備主機名稱（例如 `infralens.example.com`）與對應的憑證，可用公司內部 CA 或 Let's Encrypt 簽發。接著二擇一：

**方式 A：由 InfraLens 直接提供 HTTPS**

```sh
./bin/infralens -no-open -addr 0.0.0.0:8443 \
  -tls-cert /etc/infralens/tls/fullchain.pem \
  -tls-key /etc/infralens/tls/privkey.pem \
  -public-url https://infralens.example.com:8443
```

使用 `infra/scripts/infralens.sh` 時，改在 `infra/.env` 設定：

```sh
INFRALENS_ADDR=0.0.0.0:8443
INFRALENS_TLS_CERT=/etc/infralens/tls/fullchain.pem
INFRALENS_TLS_KEY=/etc/infralens/tls/privkey.pem
INFRALENS_PUBLIC_URL=https://infralens.example.com:8443
```

- 憑證只在啟動時讀取，更新憑證後請 `infra/scripts/infralens.sh restart`。
- 最低 TLS 1.2。私鑰檔請設為只有執行帳號可讀（`chmod 600`）。
- 記得在防火牆開放該連接埠。

**方式 B：放在反向代理後面**

已有 nginx、Caddy 或負載平衡器時，由代理處理 TLS，InfraLens 維持只監聽本機，只需設定公開網址：

```sh
INFRALENS_ADDR=127.0.0.1:8787
INFRALENS_PUBLIC_URL=https://infralens.example.com
```

代理須轉送原本的 `Host` 標頭，且只以 HTTPS 對外。Caddy 範例：

```
infralens.example.com {
  reverse_proxy 127.0.0.1:8787
}
```

nginx 範例（`location /` 內）：

```
proxy_pass http://127.0.0.1:8787;
proxy_set_header Host $host;
client_max_body_size 5m;
```

**兩種方式共同的行為**

- 服務只回應公開網址與本機監聽位址這兩個 Host，並檢查瀏覽器的 `Origin`，其他來源一律回傳 403（防止 DNS rebinding 與跨站請求）。
- 經由公開網址的回應會加上 `Strict-Transport-Security`，工作階段 Cookie 標為 `Secure`。
- 在伺服器本機仍可用 `http://127.0.0.1:<埠>`（方式 B）或 `https://127.0.0.1:<埠>`（方式 A）操作。
- 登入失敗鎖定以帳號計算（連續 5 次鎖 1 分鐘）。對外開放後，知道帳號名稱的人可以讓該帳號暫時無法登入；建議只在公司內網或 VPN 內開放。

## 5. 資料庫管理腳本

`infra/scripts/db.sh <指令>`：

| 指令                       | 說明                                                                                    |
| -------------------------- | --------------------------------------------------------------------------------------- |
| `up`                       | 啟動資料庫，等待就緒並套用 migration，最後印出 `DATABASE_URL`                           |
| `down`                     | 停止並移除容器，保留資料卷                                                              |
| `status`                   | 容器狀態與已套用的 migration                                                            |
| `logs`                     | 追蹤資料庫日誌                                                                          |
| `psql [app\|owner\|super]` | 開啟互動式 psql，預設使用服務帳號                                                       |
| `migrate`                  | 套用尚未執行的 migration                                                                |
| `test`                     | 資料庫煙霧測試（交易內執行並回滾）                                                      |
| `gotest [參數]`            | 重建 `infralens_test` 資料庫並執行 `go test ./...`                                      |
| `e2e [參數]`               | 重建 `infralens_test`、建立測試管理員，以資料庫模式執行 Playwright（需先 `make build`） |
| `url`                      | 顯示服務用的 `DATABASE_URL`                                                             |
| `backup`                   | 以 `pg_dump` 備份至 `infra/backups/`                                                    |
| `restore <檔案>`           | 以備份檔覆蓋資料庫（需輸入 `yes` 確認）                                                 |
| `reset`                    | 刪除資料卷並重建，所有資料會消失（需輸入 `yes` 確認）                                   |

需要確認的指令可以加 `YES=1` 略過確認。資料庫設定細節見 [infra/README.md](../infra/README.md)。

## 6. 疑難排解

| 訊息或狀況                                              | 原因與處理                                                                                                                   |
| ------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------- |
| `Docker daemon 未啟動，請先開啟 Docker Desktop`         | 啟動 Docker Desktop（或 `systemctl start docker`）後重試                                                                     |
| `資料庫在 120 秒內沒有就緒`                             | 以 `infra/scripts/db.sh logs` 查看原因，常見為磁碟空間不足或連接埠被占用                                                     |
| 連接埠 5432 已被占用                                    | 修改 `infra/.env` 的 `POSTGRES_PORT`，重新執行 `up`，並使用新的 `DATABASE_URL`                                               |
| `資料庫尚未初始化` 或 `資料庫版本 … 落後於程式需要的 …` | 執行 `infra/scripts/db.sh migrate`                                                                                           |
| `資料庫版本 … 比程式新`                                 | 程式版本較舊，請更新並重新建置                                                                                               |
| `無法連線資料庫`                                        | 確認資料庫已啟動（`status`），且 `DATABASE_URL` 的密碼與 `infra/.env` 一致                                                   |
| `監聽非本機位址時須設定 TLS 憑證…`                      | 非 `127.0.0.1` 的 `-addr` 須同時設定 `-tls-cert`、`-tls-key` 與 `-public-url`，見 4.6                                        |
| 其他電腦開啟網址時顯示 `Forbidden`                      | 網址的主機名稱與 `-public-url` 不一致，或反向代理沒有轉送 `Host` 標頭                                                        |
| 登入頁顯示「帳號或密碼錯誤」                            | 確認帳號為小寫；連續失敗 5 次會鎖定 1 分鐘                                                                                   |
| 忘記唯一管理員的密碼                                    | 以 `-create-admin` 建立另一個管理員帳號，登入後在「系統管理」重設原帳號密碼                                                  |
| 更改 `infra/.env` 的密碼後無法連線                      | 帳號只在資料卷第一次初始化時建立。請以 `infra/scripts/db.sh psql super` 執行 `ALTER ROLE` 同步，或在不需要資料時執行 `reset` |
| 畫面出現「登入已逾時」                                  | 閒置超過 12 小時或登入滿 7 天。重新登入後，未儲存的修改仍保留                                                                |
