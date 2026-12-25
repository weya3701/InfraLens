-- 0003 刪除機台
-- 版本與稽核紀錄只能新增，所以刪除機台是封存（設定 archived_at），不刪資料列。
-- 機台代號只在未封存的機台間唯一，刪除後可以用同一個代號重新登錄。

ALTER TABLE machines DROP CONSTRAINT machines_customer_id_code_key;
CREATE UNIQUE INDEX machines_customer_id_code_active
  ON machines (customer_id, code) WHERE archived_at IS NULL;
