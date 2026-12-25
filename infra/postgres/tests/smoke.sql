-- 資料庫煙霧測試：以超級使用者連線，透過 SET ROLE 模擬兩個帳號。
-- 全部在一筆交易內執行並 ROLLBACK，不留下任何資料。
-- 對應設計文件驗收條件：草稿儲存、上線、跨機台錯誤引用與凍版保護。
\set ON_ERROR_STOP 1
\set QUIET 1
BEGIN;

-- 1. 服務帳號：建立資料、儲存草稿、上線
SET LOCAL ROLE infralens_app;

CREATE TEMP TABLE ids (user_id uuid, machine_id uuid, machine2_id uuid);
WITH u AS (
  INSERT INTO users (subject, display_name) VALUES ('smoke|tester', 'Smoke Tester') RETURNING id
), c AS (
  INSERT INTO customers (name) VALUES ('SMOKE-ACME') RETURNING id
), m AS (
  INSERT INTO machines (customer_id, code) SELECT id, 'M01' FROM c RETURNING id, customer_id
), m2 AS (
  INSERT INTO machines (customer_id, code) SELECT id, 'M02' FROM c RETURNING id
)
INSERT INTO ids SELECT (SELECT id FROM u) AS user_id, (SELECT id FROM m) AS machine_id, (SELECT id FROM m2) AS machine2_id;

-- 草稿與第一次儲存（drafts → draft_saves 外鍵延後檢查）
WITH d AS (
  INSERT INTO drafts (machine_id, title, created_by)
  SELECT machine_id, '首次建置', user_id FROM ids RETURNING id
)
INSERT INTO draft_saves (draft_id, save_no, schema_version, document, saved_by)
SELECT d.id, 1, '4.3', '{"format":"4.3"}', ids.user_id FROM d, ids;

-- 上線：寫入版本、項目、核對紀錄並切換線上版本
CREATE TEMP TABLE rev (id uuid);
WITH r AS (
  INSERT INTO revisions (machine_id, revision_no, kind, schema_version, document, sha256, created_by)
  SELECT machine_id, 1, 'live', '4.3', '{"format":"4.3"}',
         sha256(convert_to('{"format":"4.3"}', 'UTF8')), user_id
  FROM ids RETURNING id
)
INSERT INTO rev SELECT id FROM r;
INSERT INTO revision_items (revision_id, object_group, object_id) SELECT id, 'devices', 'h1' FROM rev;
INSERT INTO activations (revision_id, verified_by, verified_at, evidence)
  SELECT id, '現場人員', now(), '安裝照片' FROM rev;
UPDATE machines SET live_revision_id = (SELECT id FROM rev) WHERE id = (SELECT machine_id FROM ids);
INSERT INTO audit_log (user_id, machine_id, action) SELECT user_id, machine_id, 'activate' FROM ids;
SET CONSTRAINTS ALL IMMEDIATE;
\echo ok  服務帳號可儲存草稿並上線

-- 2. 服務帳號不能修改或刪除凍結版本（沒有權限）
DO $$ BEGIN
  UPDATE revisions SET order_ref = 'x';
  RAISE EXCEPTION 'FAIL: infralens_app 竟可 UPDATE revisions';
EXCEPTION WHEN insufficient_privilege THEN NULL; END $$;
DO $$ BEGIN
  DELETE FROM revisions;
  RAISE EXCEPTION 'FAIL: infralens_app 竟可 DELETE revisions';
EXCEPTION WHEN insufficient_privilege THEN NULL; END $$;
DO $$ BEGIN
  DELETE FROM audit_log;
  RAISE EXCEPTION 'FAIL: infralens_app 竟可 DELETE audit_log';
EXCEPTION WHEN insufficient_privilege THEN NULL; END $$;
\echo ok  服務帳號無法修改或刪除版本與稽核紀錄

-- 3. 跨機台錯誤引用：M02 不能指向 M01 的版本
DO $$ BEGIN
  UPDATE machines SET live_revision_id = (SELECT id FROM rev) WHERE id = (SELECT machine2_id FROM ids);
  RAISE EXCEPTION 'FAIL: 機台可引用其他機台的版本';
EXCEPTION WHEN foreign_key_violation THEN NULL; END $$;
\echo ok  機台無法引用其他機台的版本

-- 4. 資料表擁有者也會被觸發器擋下
RESET ROLE;
SET LOCAL ROLE infralens_owner;
DO $$ BEGIN
  UPDATE revisions SET order_ref = 'x';
  RAISE EXCEPTION 'FAIL: infralens_owner 竟可 UPDATE revisions';
EXCEPTION WHEN raise_exception THEN
  IF SQLERRM NOT LIKE '%只能新增%' THEN RAISE; END IF;
END $$;
DO $$ BEGIN
  DELETE FROM activations;
  RAISE EXCEPTION 'FAIL: infralens_owner 竟可 DELETE activations';
EXCEPTION WHEN raise_exception THEN
  IF SQLERRM NOT LIKE '%只能新增%' THEN RAISE; END IF;
END $$;
DO $$ BEGIN
  TRUNCATE revision_items;
  RAISE EXCEPTION 'FAIL: infralens_owner 竟可 TRUNCATE revision_items';
EXCEPTION WHEN raise_exception THEN
  IF SQLERRM NOT LIKE '%只能新增%' THEN RAISE; END IF;
END $$;
\echo ok  資料表擁有者無法修改、刪除或清空凍結資料

ROLLBACK;
\echo 煙霧測試全部通過
