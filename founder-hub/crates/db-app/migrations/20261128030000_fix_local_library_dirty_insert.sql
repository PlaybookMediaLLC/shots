-- Ensure local_library_dirty_insert stamps current epoch ms when NEW.dirtied_at_ms <= 0
-- so ON CONFLICT updates never preserve a stale dirtied_at_ms.
DROP TRIGGER IF EXISTS local_library_dirty_insert;
CREATE TRIGGER local_library_dirty_insert
AFTER INSERT ON e2ee_dirty_rows
WHEN EXISTS (SELECT 1 FROM local_library_connections WHERE library_workspace_id = NEW.workspace_id)
  AND NOT EXISTS (
    SELECT 1 FROM e2ee_apply_guard
    WHERE workspace_id = NEW.workspace_id AND table_name = NEW.table_name AND row_id = NEW.row_id
  )
BEGIN
  INSERT INTO e2ee_dirty_rows (workspace_id, table_name, row_id, dirtied_at_ms)
  SELECT account_user_id, NEW.table_name,
    CASE WHEN NEW.table_name = 'humans' AND NEW.row_id = library_workspace_id
      THEN account_user_id ELSE NEW.row_id END,
    CASE WHEN NEW.dirtied_at_ms > 0
      THEN NEW.dirtied_at_ms
      ELSE CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER) END
  FROM local_library_connections
  WHERE library_workspace_id = NEW.workspace_id
    AND account_user_id != NEW.workspace_id
  ON CONFLICT(workspace_id, table_name, row_id) DO UPDATE SET
    generation = e2ee_dirty_rows.generation + 1,
    dirtied_at_ms = MAX(e2ee_dirty_rows.dirtied_at_ms, excluded.dirtied_at_ms);
END;
