-- 0005 自訂設備類別
-- 內建類別（server、switch、firewall）固定存在，不在此表。系統管理員可新增其他類別，
-- 每個類別指定基礎類型，決定規格提醒、能否作為防火牆規則的防火牆與圖示。
-- 機台文件的 deviceKinds 保存用到的類別定義快照：草稿讀取與儲存時以此表的最新定義
-- 取代；類別刪除後，已使用的文件保留快照，仍可開啟與儲存。

CREATE TABLE device_kinds (
  id text PRIMARY KEY CHECK (id ~ '^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$' AND id NOT IN ('server', 'switch', 'firewall')),
  name text NOT NULL CHECK (btrim(name) <> '' AND length(name) <= 100),
  base text NOT NULL CHECK (base IN ('server', 'switch', 'firewall')),
  updated_by uuid NOT NULL REFERENCES users,
  updated_at timestamptz NOT NULL DEFAULT now()
);

GRANT SELECT, INSERT, UPDATE, DELETE ON device_kinds TO infralens_app;
