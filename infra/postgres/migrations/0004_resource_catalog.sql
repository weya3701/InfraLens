-- 0004 中央部署資源目錄
-- 儲存庫與部署資源改由系統管理員集中維護，所有客戶共用。機台文件只保存部署標籤
-- （標籤列出目錄中的資源 ID），草稿讀取與儲存時由目錄帶入最新內容；下單與上線時
-- 連同當下的資源內容一起凍結在版本中，之後修改目錄不影響已凍結的版本。
-- data 為與機台文件相同格式的物件（含 id），欄位由程式依文件格式驗證。

CREATE TABLE catalog_items (
  id text PRIMARY KEY CHECK (id ~ '^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$'),
  kind text NOT NULL CHECK (kind IN ('repositories', 'artifacts')),
  data jsonb NOT NULL CHECK (jsonb_typeof(data) = 'object' AND data->>'id' = id),
  updated_by uuid NOT NULL REFERENCES users,
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON catalog_items ((data->>'repositoryId')) WHERE kind = 'artifacts';

GRANT SELECT, INSERT, UPDATE, DELETE ON catalog_items TO infralens_app;
