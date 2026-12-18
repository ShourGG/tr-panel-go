package db

import (
	"database/sql"
	_ "embed"
	"fmt"
	_ "github.com/glebarez/go-sqlite"
	"log"
	"os"
	"path/filepath"
	"strings"

	"terraria-panel/models"
	"terraria-panel/roomcoord"
)

//go:embed schema.sql
var schemaSQL string
var DB *sql.DB

const panelSQLiteBusyTimeoutMS = 5000

// panelSQLiteDataSourceName applies the connection-scoped pragmas to every
// pooled SQLite connection. Executing PRAGMA through DB.Exec would only
// configure whichever physical connection happened to be selected, so the
// DSN is the stable boundary for busy handling. WAL keeps readers available
// while a long writer transaction is in progress.
func panelSQLiteDataSourceName(dbPath string) string {
	if strings.HasPrefix(dbPath, ":") {
		return dbPath
	}
	separator := "?"
	if strings.Contains(dbPath, "?") {
		separator = "&"
	}
	return fmt.Sprintf("%s%s_pragma=journal_mode(WAL)&_pragma=busy_timeout(%d)", dbPath, separator, panelSQLiteBusyTimeoutMS)
}

func Init(dbPath string) error {
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	// All panel instances opening this database must share the same advisory
	// room lock directory. Bind it before handlers/services are initialized so
	// lifecycle and mutation coordinators cannot silently remain process-local.
	if strings.HasPrefix(dbPath, ":") {
		// A memory database has no shared filesystem identity. Do not leave a
		// lock directory inherited from a preceding file-backed test/run.
		if err := roomcoord.ConfigureProcessLockDirectory(""); err != nil {
			return fmt.Errorf("禁用内存数据库房间跨进程锁失败: %w", err)
		}
	} else {
		if err := roomcoord.ConfigureProcessLockDirectory(filepath.Join(dir, ".room-locks")); err != nil {
			return fmt.Errorf("配置房间跨进程锁失败: %w", err)
		}
	}
	// Schema and data migrations can rebuild tables and create indexes. A
	// second panel process opening the same DATA_DIR must wait for the first
	// process to finish the complete initialization sequence, rather than
	// entering SQLite halfway through a migration and relying on busy retries.
	var releaseInitLock func()
	if !strings.HasPrefix(dbPath, ":") {
		var lockErr error
		releaseInitLock, lockErr = roomcoord.AcquireProcessNamespaceLock("database-init")
		if lockErr != nil {
			return fmt.Errorf("获取数据库初始化跨进程锁失败: %w", lockErr)
		}
		defer releaseInitLock()
	}
	var err error
	DB, err = sql.Open("sqlite", panelSQLiteDataSourceName(dbPath))
	if err != nil {
		return err
	}
	DB.SetMaxOpenConns(25)
	DB.SetMaxIdleConns(5)
	// Migrate the outbox before applying schema.sql. schema.sql also creates
	// indexes on the newest columns; an older database would otherwise fail
	// while creating those indexes before the column migration can run.
	if err := ensurePlayerCommandOutboxSchema(); err != nil {
		_ = DB.Close()
		DB = nil
		return fmt.Errorf("玩家命令 outbox 预迁移失败: %w", err)
	}
	if _, err := DB.Exec(schemaSQL); err != nil {
		_ = DB.Close()
		DB = nil
		return err
	}
	if err := ensurePlayerTShockBanTicketSchema(); err != nil {
		_ = DB.Close()
		DB = nil
		return fmt.Errorf("TShock 玩家封禁票据迁移失败: %w", err)
	}
	if err := ensurePlayerSessionHistorySchema(); err != nil {
		_ = DB.Close()
		DB = nil
		return fmt.Errorf("玩家会话历史表迁移失败: %w", err)
	}
	if err := ensureRoomProcessGenerationSchema(); err != nil {
		_ = DB.Close()
		DB = nil
		return fmt.Errorf("房间运行 generation 字段迁移失败: %w", err)
	}
	if err := migrateDatabase(); err != nil {
		log.Printf("数据库迁移警告: %v", err)
	}
	if err := applyPerformanceIndexes(); err != nil {
		log.Printf("性能索引创建警告: %v", err)
	}
	log.Println("数据库初始化成功:", dbPath)
	return nil
}

// ensurePlayerTShockBanTicketSchema binds each durable ticket snapshot to the
// concrete room-scoped SQLite file from which it was captured. A replacement
// database can reuse numeric ticket IDs and identical-looking metadata; file
// identity prevents a late acknowledgement for the old database from
// finalizing state against the replacement.
func ensurePlayerTShockBanTicketSchema() error {
	if DB == nil {
		return fmt.Errorf("数据库未初始化")
	}
	var count int
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('player_tshock_ban_tickets')
		WHERE lower(name) = 'database_identity'
	`).Scan(&count); err != nil {
		return fmt.Errorf("读取 player_tshock_ban_tickets.database_identity 结构失败: %w", err)
	}
	if count == 0 {
		if _, err := DB.Exec(`ALTER TABLE player_tshock_ban_tickets ADD COLUMN database_identity TEXT NOT NULL DEFAULT ''`); err != nil {
			return fmt.Errorf("添加 player_tshock_ban_tickets.database_identity 失败: %w", err)
		}
	}
	return nil
}

// ensureRoomProcessGenerationSchema upgrades pre-generation databases before
// any runtime status writer can observe them. CREATE TABLE IF NOT EXISTS in
// schema.sql does not add a column to an existing rooms table, so this must be
// an explicit, idempotent migration. A non-zero generation is an ownership
// proof; malformed negative values are rejected instead of being silently
// converted into a different runtime identity.
func ensureRoomProcessGenerationSchema() error {
	if DB == nil {
		return fmt.Errorf("数据库未初始化")
	}
	var count int
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('rooms')
		WHERE lower(name) = 'process_generation'
	`).Scan(&count); err != nil {
		return fmt.Errorf("读取 rooms.process_generation 结构失败: %w", err)
	}
	if count == 0 {
		if _, err := DB.Exec(`ALTER TABLE rooms ADD COLUMN process_generation INTEGER NOT NULL DEFAULT 0`); err != nil {
			return fmt.Errorf("添加 rooms.process_generation 失败: %w", err)
		}
	}
	var invalid int
	if err := DB.QueryRow(`
		SELECT COUNT(*) FROM rooms
		WHERE process_generation IS NULL
		   OR typeof(process_generation) <> 'integer'
		   OR process_generation < 0
		   OR process_generation > ?
	`, int64(models.MaxPersistedProcessGeneration)).Scan(&invalid); err != nil {
		return fmt.Errorf("检查 rooms.process_generation 值失败: %w", err)
	}
	if invalid != 0 {
		return fmt.Errorf("rooms.process_generation 存在 %d 个非法值", invalid)
	}
	return nil
}

type sqliteColumnInfo struct {
	name    string
	notNull bool
}

// ensurePlayerSessionHistorySchema makes room deletion detach historical
// sessions instead of erasing them. Existing databases used a NOT NULL
// room_id with ON DELETE CASCADE, so adding snapshot columns alone is not
// enough; SQLite requires a transactional table rebuild to change that
// constraint safely.
func ensurePlayerSessionHistorySchema() error {
	rows, err := DB.Query(`PRAGMA table_info(player_sessions)`)
	if err != nil {
		return fmt.Errorf("读取 player_sessions 结构失败: %w", err)
	}
	columns := make(map[string]sqliteColumnInfo)
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return fmt.Errorf("读取 player_sessions 字段失败: %w", err)
		}
		columns[strings.ToLower(name)] = sqliteColumnInfo{name: name, notNull: notNull != 0}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历 player_sessions 字段失败: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("关闭 player_sessions 结构结果失败: %w", err)
	}

	roomIDColumn, hasRoomID := columns["room_id"]
	_, hasRoomNameSnapshot := columns["room_name_snapshot"]
	_, hasServerTypeSnapshot := columns["server_type_snapshot"]
	if hasRoomID && !roomIDColumn.notNull && hasRoomNameSnapshot && hasServerTypeSnapshot {
		return nil
	}
	if !hasRoomID {
		return fmt.Errorf("player_sessions 缺少 room_id 字段")
	}

	roomNameExpr := "COALESCE(r.name, '')"
	if hasRoomNameSnapshot {
		roomNameExpr = "COALESCE(NULLIF(ps.room_name_snapshot, ''), r.name, '')"
	}
	serverTypeExpr := "COALESCE(r.server_type, '')"
	if hasServerTypeSnapshot {
		serverTypeExpr = "COALESCE(NULLIF(ps.server_type_snapshot, ''), r.server_type, '')"
	}

	tx, err := DB.Begin()
	if err != nil {
		return fmt.Errorf("开始 player_sessions 迁移事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	statements := []string{
		`DROP TABLE IF EXISTS player_sessions_history_migration`,
		`CREATE TABLE player_sessions_history_migration (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			player_id INTEGER NOT NULL,
			room_id INTEGER,
			room_name_snapshot TEXT DEFAULT '',
			server_type_snapshot TEXT DEFAULT '',
			join_time DATETIME NOT NULL,
			leave_time DATETIME,
			duration INTEGER DEFAULT 0,
			ip_address TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE CASCADE,
			FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE SET NULL
		)`,
		fmt.Sprintf(`INSERT INTO player_sessions_history_migration (
			id, player_id, room_id, room_name_snapshot, server_type_snapshot,
			join_time, leave_time, duration, ip_address, created_at
		)
		SELECT ps.id, ps.player_id, ps.room_id, %s, %s,
			ps.join_time, ps.leave_time, ps.duration, ps.ip_address, ps.created_at
		FROM player_sessions ps
		LEFT JOIN rooms r ON r.id = ps.room_id`, roomNameExpr, serverTypeExpr),
		`DROP TABLE player_sessions`,
		`ALTER TABLE player_sessions_history_migration RENAME TO player_sessions`,
		`CREATE INDEX idx_player_sessions_player_id ON player_sessions(player_id)`,
		`CREATE INDEX idx_player_sessions_room_id ON player_sessions(room_id)`,
		`CREATE INDEX idx_player_sessions_join_time ON player_sessions(join_time)`,
		`CREATE INDEX idx_player_sessions_player_time ON player_sessions(player_id, join_time DESC)`,
		`CREATE INDEX idx_player_sessions_room_time ON player_sessions(room_id, join_time DESC)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("执行 player_sessions 迁移失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 player_sessions 迁移失败: %w", err)
	}
	log.Println("player_sessions 历史保留结构迁移完成")
	return nil
}

// ensurePlayerCommandOutboxSchema upgrades databases created before the
// durable player-command outbox was introduced. schema.sql creates the full
// table for new databases, but CREATE TABLE IF NOT EXISTS does not add columns
// to an older installation. Keep this migration idempotent and use constants
// for all identifiers so a legacy database cannot turn migration into dynamic
// SQL.
func ensurePlayerCommandOutboxSchema() error {
	if DB == nil {
		return fmt.Errorf("数据库未初始化")
	}
	tx, err := DB.Begin()
	if err != nil {
		return fmt.Errorf("开始 player_command_outbox 迁移事务失败: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`
		CREATE TABLE IF NOT EXISTS player_command_outbox (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			room_id INTEGER,
			player_id INTEGER,
			room_name_snapshot TEXT NOT NULL DEFAULT '',
			server_type_snapshot TEXT NOT NULL DEFAULT '',
			player_name TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL DEFAULT '',
			command TEXT NOT NULL DEFAULT '',
			reason TEXT NOT NULL DEFAULT '',
			desired_banned BOOLEAN,
			pid INTEGER NOT NULL DEFAULT 0,
			generation INTEGER NOT NULL DEFAULT 0,
			written_bytes INTEGER NOT NULL DEFAULT 0,
			dispatch_outcome TEXT NOT NULL DEFAULT 'not_attempted',
			status TEXT NOT NULL DEFAULT 'pending',
			attempts INTEGER NOT NULL DEFAULT 0,
			attempt_started_at DATETIME,
			sent_at DATETIME,
			resolved_at DATETIME,
			last_error TEXT NOT NULL DEFAULT '',
			reconciliation_status TEXT NOT NULL DEFAULT '',
			reconciliation_note TEXT NOT NULL DEFAULT '',
			reconciled_by TEXT NOT NULL DEFAULT '',
			reconciled_at DATETIME,
			retry_of_id INTEGER,
			retry_confirmed BOOLEAN NOT NULL DEFAULT 0,
			retry_requested_by TEXT NOT NULL DEFAULT '',
			retry_note TEXT NOT NULL DEFAULT '',
			retry_requested_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE SET NULL,
			FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE SET NULL
		)
	`); err != nil {
		return fmt.Errorf("创建 player_command_outbox 失败: %w", err)
	}

	columns := make(map[string]bool)
	rows, err := tx.Query(`PRAGMA table_info(player_command_outbox)`)
	if err != nil {
		return fmt.Errorf("读取 player_command_outbox 结构失败: %w", err)
	}
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return fmt.Errorf("读取 player_command_outbox 字段失败: %w", err)
		}
		columns[strings.ToLower(name)] = true
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("遍历 player_command_outbox 字段失败: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("关闭 player_command_outbox 结构结果失败: %w", err)
	}

	// The defaults are constants because SQLite rejects adding a column with a
	// non-constant CURRENT_TIMESTAMP default to an existing table.
	missing := []struct {
		name string
		def  string
	}{
		{name: "room_id", def: "INTEGER"},
		{name: "player_id", def: "INTEGER"},
		{name: "room_name_snapshot", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "server_type_snapshot", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "player_name", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "action", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "command", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "reason", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "desired_banned", def: "BOOLEAN"},
		{name: "pid", def: "INTEGER NOT NULL DEFAULT 0"},
		{name: "generation", def: "INTEGER NOT NULL DEFAULT 0"},
		{name: "written_bytes", def: "INTEGER NOT NULL DEFAULT 0"},
		{name: "dispatch_outcome", def: "TEXT NOT NULL DEFAULT 'not_attempted'"},
		{name: "status", def: "TEXT NOT NULL DEFAULT 'pending'"},
		{name: "attempts", def: "INTEGER NOT NULL DEFAULT 0"},
		{name: "attempt_started_at", def: "DATETIME"},
		{name: "sent_at", def: "DATETIME"},
		{name: "resolved_at", def: "DATETIME"},
		{name: "last_error", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "reconciliation_status", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "reconciliation_note", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "reconciled_by", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "reconciled_at", def: "DATETIME"},
		{name: "retry_of_id", def: "INTEGER"},
		{name: "retry_confirmed", def: "BOOLEAN NOT NULL DEFAULT 0"},
		{name: "retry_requested_by", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "retry_note", def: "TEXT NOT NULL DEFAULT ''"},
		{name: "retry_requested_at", def: "DATETIME"},
		{name: "created_at", def: "DATETIME NOT NULL DEFAULT ''"},
		{name: "updated_at", def: "DATETIME NOT NULL DEFAULT ''"},
	}
	for _, column := range missing {
		if columns[column.name] {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE player_command_outbox ADD COLUMN " + column.name + " " + column.def); err != nil {
			return fmt.Errorf("添加 player_command_outbox.%s 失败: %w", column.name, err)
		}
	}
	if err := validatePlayerCommandOutboxNumericValues(tx); err != nil {
		return err
	}

	// If the dispatch_outcome column did not exist in the legacy table, the
	// ALTER TABLE above necessarily filled it with not_attempted. In that one
	// case only, derive the canonical outcome from the already persisted status.
	// A present column is treated as authoritative: NULL, blank, unknown, or a
	// status/outcome mismatch is corruption and must abort the migration rather
	// than silently rewriting delivery evidence.
	dispatchOutcomeWasMissing := !columns["dispatch_outcome"]
	type normalizedOutboxState struct {
		id              int64
		status          string
		dispatchOutcome string
	}
	normalized := make([]normalizedOutboxState, 0)
	stateRows, err := tx.Query(`
		SELECT id, status, dispatch_outcome
		FROM player_command_outbox
		ORDER BY id
	`)
	if err != nil {
		return fmt.Errorf("读取 player_command_outbox 状态失败: %w", err)
	}
	for stateRows.Next() {
		var id int64
		var status, dispatchOutcome sql.NullString
		if err := stateRows.Scan(&id, &status, &dispatchOutcome); err != nil {
			_ = stateRows.Close()
			return fmt.Errorf("读取 player_command_outbox 状态字段失败: %w", err)
		}
		canonicalStatus, canonicalOutcome, err := normalizePlayerCommandOutboxState(
			id, status, dispatchOutcome, dispatchOutcomeWasMissing,
		)
		if err != nil {
			_ = stateRows.Close()
			return err
		}
		normalized = append(normalized, normalizedOutboxState{
			id:              id,
			status:          canonicalStatus,
			dispatchOutcome: canonicalOutcome,
		})
	}
	if err := stateRows.Err(); err != nil {
		_ = stateRows.Close()
		return fmt.Errorf("遍历 player_command_outbox 状态失败: %w", err)
	}
	if err := stateRows.Close(); err != nil {
		return fmt.Errorf("关闭 player_command_outbox 状态结果失败: %w", err)
	}

	for _, state := range normalized {
		if _, err := tx.Exec(`
			UPDATE player_command_outbox
			SET room_name_snapshot = COALESCE(room_name_snapshot, ''),
				server_type_snapshot = COALESCE(server_type_snapshot, ''),
				player_name = COALESCE(player_name, ''),
				action = COALESCE(action, ''),
				command = COALESCE(command, ''),
				reason = COALESCE(reason, ''),
				pid = CASE WHEN COALESCE(pid, 0) < 0 THEN 0 ELSE COALESCE(pid, 0) END,
				generation = CASE WHEN COALESCE(generation, 0) < 0 THEN 0 ELSE COALESCE(generation, 0) END,
				written_bytes = CASE WHEN COALESCE(written_bytes, 0) < 0 THEN 0 ELSE COALESCE(written_bytes, 0) END,
				attempts = CASE WHEN COALESCE(attempts, 0) < 0 THEN 0 ELSE COALESCE(attempts, 0) END,
				status = ?,
				dispatch_outcome = ?,
				sent_at = CASE
					WHEN ? IN ('sent', 'completed', 'local_persist_failed')
						AND TRIM(COALESCE(sent_at, '')) = '' THEN CURRENT_TIMESTAMP
					ELSE sent_at
				END,
				resolved_at = CASE
					WHEN ? IN ('failed', 'uncertain', 'local_persist_failed', 'completed')
						AND TRIM(COALESCE(resolved_at, '')) = '' THEN CURRENT_TIMESTAMP
					ELSE resolved_at
				END,
				created_at = CASE WHEN TRIM(COALESCE(created_at, '')) = '' THEN CURRENT_TIMESTAMP ELSE created_at END,
				updated_at = CASE WHEN TRIM(COALESCE(updated_at, '')) = '' THEN CURRENT_TIMESTAMP ELSE updated_at END
			WHERE id = ?
		`, state.status, state.dispatchOutcome, state.status, state.status, state.id); err != nil {
			return fmt.Errorf("规范化 player_command_outbox 旧记录失败: %w", err)
		}
	}
	for _, indexSQL := range []string{
		`CREATE INDEX IF NOT EXISTS idx_player_command_outbox_status ON player_command_outbox(status, updated_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_player_command_outbox_room ON player_command_outbox(room_id, created_at DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_player_command_outbox_retry_parent ON player_command_outbox(retry_of_id) WHERE retry_of_id IS NOT NULL`,
	} {
		if _, err := tx.Exec(indexSQL); err != nil {
			return fmt.Errorf("创建 player_command_outbox 索引失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 player_command_outbox 迁移失败: %w", err)
	}
	return nil
}

// validatePlayerCommandOutboxNumericValues refuses to reinterpret malformed
// legacy data as a valid runtime identity or delivery counter. SQLite columns
// declared INTEGER still accept TEXT/REAL values, so both the storage class
// and the signed range must be checked explicitly before normalization.
func validatePlayerCommandOutboxNumericValues(tx *sql.Tx) error {
	checks := []struct {
		name      string
		predicate string
		args      []any
	}{
		{
			name:      "room_id",
			predicate: `room_id IS NOT NULL AND (typeof(room_id) <> 'integer' OR room_id < 0)`,
		},
		{
			name:      "player_id",
			predicate: `player_id IS NOT NULL AND (typeof(player_id) <> 'integer' OR player_id < 0)`,
		},
		{
			name:      "pid",
			predicate: `pid IS NOT NULL AND (typeof(pid) <> 'integer' OR pid < 0)`,
		},
		{
			name:      "generation",
			predicate: `generation IS NOT NULL AND (typeof(generation) <> 'integer' OR generation < 0 OR generation > ?)`,
			args:      []any{int64(models.MaxPersistedProcessGeneration)},
		},
		{
			name:      "written_bytes",
			predicate: `written_bytes IS NOT NULL AND (typeof(written_bytes) <> 'integer' OR written_bytes < 0)`,
		},
		{
			name:      "attempts",
			predicate: `attempts IS NOT NULL AND (typeof(attempts) <> 'integer' OR attempts < 0)`,
		},
		{
			name:      "retry_of_id",
			predicate: `retry_of_id IS NOT NULL AND (typeof(retry_of_id) <> 'integer' OR retry_of_id <= 0 OR retry_of_id = id)`,
		},
	}
	for _, check := range checks {
		var invalid int
		query := `SELECT COUNT(*) FROM player_command_outbox WHERE ` + check.predicate
		if err := tx.QueryRow(query, check.args...).Scan(&invalid); err != nil {
			return fmt.Errorf("检查 player_command_outbox.%s 值失败: %w", check.name, err)
		}
		if invalid != 0 {
			return fmt.Errorf("player_command_outbox.%s 存在 %d 个非法值，拒绝迁移", check.name, invalid)
		}
	}
	var danglingParents int
	if err := tx.QueryRow(`
		SELECT COUNT(*)
		FROM player_command_outbox child
		WHERE child.retry_of_id IS NOT NULL
		  AND NOT EXISTS (
			  SELECT 1 FROM player_command_outbox parent
			  WHERE parent.id = child.retry_of_id
		  )
	`).Scan(&danglingParents); err != nil {
		return fmt.Errorf("检查 player_command_outbox.retry_of_id parent 关系失败: %w", err)
	}
	if danglingParents != 0 {
		return fmt.Errorf("player_command_outbox.retry_of_id 存在 %d 个悬空 parent，拒绝迁移", danglingParents)
	}
	return nil
}

func normalizePlayerCommandOutboxState(id int64, status, dispatchOutcome sql.NullString, inferOutcome bool) (string, string, error) {
	if id <= 0 {
		return "", "", fmt.Errorf("player_command_outbox id 非法: %d", id)
	}
	if !status.Valid || strings.TrimSpace(status.String) == "" {
		return "", "", fmt.Errorf("player_command_outbox %d 的 status 为空或 NULL，拒绝静默归一化", id)
	}
	canonicalStatus := status.String
	if canonicalStatus == "applied" {
		// This is the only accepted legacy alias. It is converted to the
		// canonical terminal vocabulary without changing any delivery evidence.
		canonicalStatus = "completed"
	}
	var expectedOutcome string
	switch canonicalStatus {
	case "pending":
		expectedOutcome = "not_attempted"
	case "dispatching":
		expectedOutcome = "attempting"
	case "sent":
		expectedOutcome = "sent"
	case "failed":
		expectedOutcome = "known_failure"
	case "uncertain":
		expectedOutcome = "unknown"
	case "local_persist_failed":
		expectedOutcome = "local_persist_failed"
	case "completed":
		expectedOutcome = "sent"
	default:
		return "", "", fmt.Errorf("player_command_outbox %d 包含未知 status %q", id, status.String)
	}
	if inferOutcome {
		return canonicalStatus, expectedOutcome, nil
	}
	if !dispatchOutcome.Valid || strings.TrimSpace(dispatchOutcome.String) == "" {
		return "", "", fmt.Errorf("player_command_outbox %d 的 dispatch_outcome 为空或 NULL，拒绝静默归一化", id)
	}
	if dispatchOutcome.String != expectedOutcome {
		return "", "", fmt.Errorf(
			"player_command_outbox %d 的 status=%q 与 dispatch_outcome=%q 矛盾，期望 %q",
			id, canonicalStatus, dispatchOutcome.String, expectedOutcome,
		)
	}
	return canonicalStatus, expectedOutcome, nil
}

func migrateDatabase() error {
	migrations := []string{
		"ALTER TABLE rooms ADD COLUMN world_size TEXT DEFAULT 'medium'",
		"ALTER TABLE rooms ADD COLUMN difficulty TEXT DEFAULT 'normal'",
		"ALTER TABLE rooms ADD COLUMN evil_type TEXT DEFAULT 'corruption'",
		"ALTER TABLE rooms ADD COLUMN seed TEXT DEFAULT ''",
		"ALTER TABLE rooms ADD COLUMN start_time DATETIME",
		"ALTER TABLE rooms ADD COLUMN admin_token TEXT",
		"ALTER TABLE rooms ADD COLUMN world_source TEXT DEFAULT ''",
		"ALTER TABLE players ADD COLUMN room_id INTEGER DEFAULT 0",
		"ALTER TABLE players ADD COLUMN status TEXT DEFAULT 'offline'",
	}
	for _, migration := range migrations {
		if _, err := DB.Exec(migration); err != nil {
			if !strings.Contains(err.Error(), "duplicate column") &&
				!strings.Contains(err.Error(), "already exists") {
				log.Printf("迁移执行失败（可能列已存在）: %v", err)
			}
		}
	}
	if err := ensurePluginServerTable(); err != nil {
		log.Printf("插件服表迁移失败: %v", err)
	}
	if err := addServerModeColumn(); err != nil {
		log.Printf("server_mode 字段添加失败: %v", err)
	}
	if err := addCustomUIDColumn(); err != nil {
		log.Printf("custom_uid 字段添加失败: %v", err)
	}
	if err := normalizeEmptyRoomWorldFiles(); err != nil {
		log.Printf("房间世界文件补全失败: %v", err)
	}
	log.Println("数据库迁移检查完成")
	return nil
}
func addServerModeColumn() error {
	_, err := DB.Exec("ALTER TABLE users ADD COLUMN server_mode TEXT DEFAULT 'rooms'")
	if err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	log.Println("users.server_mode 字段检查完成")
	return nil
}

func addCustomUIDColumn() error {
	_, err := DB.Exec("ALTER TABLE users ADD COLUMN custom_uid TEXT DEFAULT ''")
	if err != nil && !strings.Contains(err.Error(), "duplicate column name") {
		return err
	}
	if _, err := DB.Exec("UPDATE users SET custom_uid = '' WHERE LOWER(COALESCE(custom_uid, '')) = LOWER(username)"); err != nil {
		return err
	}
	if _, err := DB.Exec("CREATE UNIQUE INDEX IF NOT EXISTS idx_users_custom_uid_unique ON users(custom_uid) WHERE custom_uid <> ''"); err != nil {
		return err
	}
	log.Println("users.custom_uid 字段检查完成")
	return nil
}

func normalizeEmptyRoomWorldFiles() error {
	_, err := DB.Exec(`
		UPDATE rooms
		SET world_file = CASE
			WHEN LOWER(TRIM(COALESCE(server_type, ''))) = 'tmodloader' THEN '.twld'
			ELSE '.wld'
		END,
		updated_at = CURRENT_TIMESTAMP
		WHERE TRIM(COALESCE(world_file, '')) = ''
	`)
	return err
}

func ensurePluginServerTable() error {
	var tableName string
	err := DB.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='plugin_server'").Scan(&tableName)
	if err == sql.ErrNoRows {
		log.Println("创建 plugin_server 表...")
		createTableSQL := `
			CREATE TABLE IF NOT EXISTS plugin_server (
				id INTEGER PRIMARY KEY CHECK (id = 1),
				name TEXT NOT NULL DEFAULT 'TShock Plugin Server',
				port INTEGER NOT NULL DEFAULT 7777,
				max_players INTEGER DEFAULT 8,
				password TEXT DEFAULT '',
				world_file TEXT DEFAULT 'plugin-test.wld',
				status TEXT DEFAULT 'stopped',
				pid INTEGER DEFAULT 0,
				start_time DATETIME,
				admin_token TEXT DEFAULT '',
				created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
				world_size INTEGER DEFAULT 2,
				world_name TEXT DEFAULT 'Plugin Test World',
				difficulty INTEGER DEFAULT 0,
				seed TEXT DEFAULT '',
				world_evil TEXT DEFAULT 'random',
				server_name TEXT DEFAULT 'TShock Plugin Server'
			)
		`
		if _, err := DB.Exec(createTableSQL); err != nil {
			return err
		}
		log.Println("plugin_server 表创建成功")
	} else {
		log.Println("检查 plugin_server 表字段...")
		addColumnIfNotExists("plugin_server", "world_size", "INTEGER DEFAULT 2")
		addColumnIfNotExists("plugin_server", "world_name", "TEXT DEFAULT 'Plugin Test World'")
		addColumnIfNotExists("plugin_server", "difficulty", "INTEGER DEFAULT 0")
		addColumnIfNotExists("plugin_server", "seed", "TEXT DEFAULT ''")
		addColumnIfNotExists("plugin_server", "world_evil", "TEXT DEFAULT 'random'")
		addColumnIfNotExists("plugin_server", "server_name", "TEXT DEFAULT 'TShock Plugin Server'")
	}
	var count int
	err = DB.QueryRow("SELECT COUNT(*) FROM plugin_server WHERE id = 1").Scan(&count)
	if err != nil {
		return err
	}
	if count == 0 {
		log.Println("插入默认插件服配置...")
		insertSQL := `
			INSERT INTO plugin_server (
				id, name, port, world_file,
				world_size, world_name, difficulty,
				seed, world_evil, server_name
			)
			VALUES (
				1, 'TShock Plugin Server', 7777, 'plugin-test.wld',
				2, 'Plugin Test World', 0,
				'', 'random', 'TShock Plugin Server'
			)
		`
		if _, err := DB.Exec(insertSQL); err != nil {
			return err
		}
		log.Println("默认插件服配置插入成功")
	}
	return nil
}
func addColumnIfNotExists(tableName, columnName, columnDef string) {
	var count int
	query := fmt.Sprintf("SELECT COUNT(*) FROM pragma_table_info('%s') WHERE name='%s'", tableName, columnName)
	err := DB.QueryRow(query).Scan(&count)
	if err != nil || count == 0 {
		alterSQL := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", tableName, columnName, columnDef)
		if _, err := DB.Exec(alterSQL); err != nil {
			log.Printf("添加字段 %s.%s 失败: %v", tableName, columnName, err)
		} else {
			log.Printf("添加字段 %s.%s 成功", tableName, columnName)
		}
	}
}
func applyPerformanceIndexes() error {
	indexes := []string{
		"CREATE INDEX IF NOT EXISTS idx_player_sessions_player_time ON player_sessions(player_id, join_time DESC)",
		"CREATE INDEX IF NOT EXISTS idx_player_sessions_room_time ON player_sessions(room_id, join_time DESC)",
		"CREATE INDEX IF NOT EXISTS idx_player_stats_updated ON player_stats(updated_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_activity_logs_type_time ON activity_logs(type, created_at DESC)",
		"CREATE INDEX IF NOT EXISTS idx_task_execution_status ON task_execution_logs(status, started_at DESC)",
	}
	for _, indexSQL := range indexes {
		if _, err := DB.Exec(indexSQL); err != nil {
			log.Printf("索引创建失败: %v", err)
		}
	}
	log.Println("性能索引创建完成")
	return nil
}

func Close() error {
	var closeErr error
	if DB != nil {
		closeErr = DB.Close()
		DB = nil
	}
	// Do not leave a lock namespace pointing at a database that is no longer
	// open. A later in-memory/test fixture must explicitly configure its own
	// namespace before acquiring room locks.
	lockErr := roomcoord.ConfigureProcessLockDirectory("")
	if closeErr != nil {
		return closeErr
	}
	return lockErr
}
