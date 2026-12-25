-- 資料庫層級的帳號權限。以超級使用者連到目標資料庫執行，需傳入 -v db=<資料庫名稱>。
-- 由 initdb/01-roles.sh（主資料庫）與 db.sh gotest（測試資料庫）共用。
ALTER DATABASE :"db" OWNER TO infralens_owner;
REVOKE ALL ON DATABASE :"db" FROM PUBLIC;
GRANT CONNECT, TEMPORARY ON DATABASE :"db" TO infralens_app;

ALTER SCHEMA public OWNER TO infralens_owner;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO infralens_app;
