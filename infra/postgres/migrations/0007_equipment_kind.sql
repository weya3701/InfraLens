-- 0007 內建類別新增「設備」（equipment）
-- 供主機、交換器、防火牆以外的設備使用，例如機械手臂、真空監測；也可作為自訂類別的基礎類型。

DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM device_kinds WHERE id = 'equipment') THEN
    RAISE EXCEPTION '自訂設備類別 equipment 與新的內建類別同名，請先在系統管理改用其他識別碼並刪除此類別';
  END IF;
END $$;

ALTER TABLE device_kinds
  DROP CONSTRAINT device_kinds_id_check,
  DROP CONSTRAINT device_kinds_base_check,
  ADD CONSTRAINT device_kinds_id_check CHECK (id ~ '^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$' AND id NOT IN ('server', 'switch', 'firewall', 'equipment')),
  ADD CONSTRAINT device_kinds_base_check CHECK (base IN ('server', 'switch', 'firewall', 'equipment'));
