-- 0002 帳號密碼登入與工作階段
-- 使用者以帳號密碼登入（第一版，日後可改接 OIDC，subject 欄位保留給外部身分）。
-- 密碼以 argon2id 雜湊保存；工作階段只保存權杖的 SHA-256。

ALTER TABLE users
  ADD COLUMN username text UNIQUE CHECK (username ~ '^[a-z0-9][a-z0-9._-]{2,63}$'),
  ADD COLUMN password_hash text,
  ADD COLUMN password_changed_at timestamptz,
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();

CREATE TABLE sessions (
  token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
  user_id uuid NOT NULL REFERENCES users,
  created_at timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at timestamptz NOT NULL
);
CREATE INDEX ON sessions (user_id);
CREATE INDEX ON memberships (user_id);

GRANT SELECT, INSERT, UPDATE, DELETE ON sessions TO infralens_app;
