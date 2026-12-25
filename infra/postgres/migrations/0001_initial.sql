-- 0001 初始資料表
-- 來源：「InfraLens 資料庫層設計」附錄：資料表定義（方案 A：管理資訊放關聯表，機台內容以整份 JSONB 保存）。
-- 以 infralens_owner 身分執行；infralens_app 角色由 initdb/01-roles.sh 建立。
-- 與附錄的差異：另加 BEFORE TRUNCATE 觸發器，讓凍結資料連資料表擁有者也無法以 TRUNCATE 清空。

CREATE TABLE users (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  subject text NOT NULL UNIQUE,
  display_name text NOT NULL,
  is_admin boolean NOT NULL DEFAULT false,
  disabled_at timestamptz
);

CREATE TABLE customers (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  name text NOT NULL UNIQUE
);

CREATE TABLE memberships (
  customer_id uuid NOT NULL REFERENCES customers,
  user_id uuid NOT NULL REFERENCES users,
  role text NOT NULL CHECK (role IN ('viewer','editor','approver')),
  PRIMARY KEY (customer_id, user_id)
);

CREATE TABLE machines (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  customer_id uuid NOT NULL REFERENCES customers,
  code text NOT NULL,
  live_revision_id uuid,
  archived_at timestamptz,
  UNIQUE (customer_id, code)
);

CREATE TABLE revisions (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  machine_id uuid NOT NULL REFERENCES machines,
  revision_no integer NOT NULL CHECK (revision_no > 0),
  kind text NOT NULL CHECK (kind IN ('order','live')),
  base_revision_id uuid,
  order_ref text,
  schema_version text NOT NULL,
  document jsonb NOT NULL CHECK (jsonb_typeof(document) = 'object'),
  sha256 bytea NOT NULL CHECK (octet_length(sha256) = 32),
  created_by uuid NOT NULL REFERENCES users,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (machine_id, revision_no),
  UNIQUE (machine_id, id),
  FOREIGN KEY (machine_id, base_revision_id) REFERENCES revisions (machine_id, id),
  CHECK (kind <> 'order' OR order_ref IS NOT NULL)
);

ALTER TABLE machines ADD FOREIGN KEY (id, live_revision_id)
  REFERENCES revisions (machine_id, id);

CREATE TABLE revision_items (
  revision_id uuid NOT NULL REFERENCES revisions,
  object_group text NOT NULL CHECK (object_group IN ('racks','devices')),
  object_id text NOT NULL,
  PRIMARY KEY (revision_id, object_id)
);

CREATE TABLE activations (
  revision_id uuid PRIMARY KEY REFERENCES revisions,
  previous_revision_id uuid REFERENCES revisions,
  verified_by text NOT NULL,
  verified_at timestamptz NOT NULL,
  evidence text NOT NULL
);

CREATE TABLE drafts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  machine_id uuid NOT NULL REFERENCES machines,
  title text NOT NULL,
  base_revision_id uuid,
  save_no integer NOT NULL DEFAULT 1,
  created_by uuid NOT NULL REFERENCES users,
  created_at timestamptz NOT NULL DEFAULT now(),
  closed_at timestamptz,
  FOREIGN KEY (machine_id, base_revision_id) REFERENCES revisions (machine_id, id)
);

CREATE TABLE draft_saves (
  draft_id uuid NOT NULL REFERENCES drafts,
  save_no integer NOT NULL,
  schema_version text NOT NULL,
  document jsonb NOT NULL CHECK (jsonb_typeof(document) = 'object'),
  saved_by uuid NOT NULL REFERENCES users,
  saved_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (draft_id, save_no)
);

ALTER TABLE drafts ADD FOREIGN KEY (id, save_no)
  REFERENCES draft_saves (draft_id, save_no) DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE audit_log (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at timestamptz NOT NULL DEFAULT now(),
  user_id uuid REFERENCES users,
  machine_id uuid REFERENCES machines,
  action text NOT NULL,
  detail jsonb NOT NULL DEFAULT '{}'
);

CREATE INDEX ON drafts (machine_id) WHERE closed_at IS NULL;
CREATE INDEX ON audit_log (machine_id, at DESC);

-- 凍版保護：版本、項目清單、核對紀錄與稽核紀錄只能新增。
CREATE FUNCTION reject_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  RAISE EXCEPTION '% 只能新增，不可修改或刪除', TG_TABLE_NAME;
END $$;

CREATE TRIGGER frozen BEFORE UPDATE OR DELETE ON revisions
  FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen BEFORE UPDATE OR DELETE ON revision_items
  FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen BEFORE UPDATE OR DELETE ON activations
  FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen BEFORE UPDATE OR DELETE ON audit_log
  FOR EACH ROW EXECUTE FUNCTION reject_change();

CREATE TRIGGER frozen_truncate BEFORE TRUNCATE ON revisions
  FOR EACH STATEMENT EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen_truncate BEFORE TRUNCATE ON revision_items
  FOR EACH STATEMENT EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen_truncate BEFORE TRUNCATE ON activations
  FOR EACH STATEMENT EXECUTE FUNCTION reject_change();
CREATE TRIGGER frozen_truncate BEFORE TRUNCATE ON audit_log
  FOR EACH STATEMENT EXECUTE FUNCTION reject_change();

-- 服務帳號權限（附錄定義）
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO infralens_app;
GRANT UPDATE ON users, customers, memberships, machines, drafts TO infralens_app;
GRANT DELETE ON memberships, draft_saves TO infralens_app;
