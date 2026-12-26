-- 0006 部署對接 API
-- 1. 新增「發佈」凍版（release）：軟體部署基準，由核准者自草稿凍結，供 Deploy pipeline 讀取。
--    不改變機櫃與設備狀態，也不切換線上版本；order_ref 欄位保存發佈單號。
-- 2. API 權杖：給 pipeline 或外部服務以 Authorization: Bearer 唯讀存取。只保存權杖的 SHA-256；
--    customer_id 為 NULL 時可讀取所有客戶。撤銷以 revoked_at 標記，不刪除，保留稽核脈絡。

ALTER TABLE revisions DROP CONSTRAINT revisions_kind_check;
ALTER TABLE revisions ADD CONSTRAINT revisions_kind_check CHECK (kind IN ('order', 'live', 'release'));
ALTER TABLE revisions ADD CONSTRAINT revisions_release_ref CHECK (kind <> 'release' OR order_ref IS NOT NULL);
CREATE INDEX ON revisions (machine_id, kind, revision_no DESC);

CREATE TABLE api_tokens (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL CHECK (btrim(name) <> '' AND length(name) <= 100),
  token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
  customer_id uuid REFERENCES customers,
  created_by uuid NOT NULL REFERENCES users,
  created_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz,
  last_used_at timestamptz,
  revoked_at timestamptz
);

GRANT SELECT, INSERT, UPDATE ON api_tokens TO infralens_app;
