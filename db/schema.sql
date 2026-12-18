-- 用户表
CREATE TABLE IF NOT EXISTS users (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username TEXT NOT NULL UNIQUE,
    password TEXT NOT NULL,
    role TEXT DEFAULT 'user',
    custom_uid TEXT DEFAULT '',
    server_mode TEXT DEFAULT 'rooms',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 房间表
CREATE TABLE IF NOT EXISTS rooms (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    server_type TEXT NOT NULL,
    world_file TEXT NOT NULL,
    port INTEGER NOT NULL,
    max_players INTEGER DEFAULT 8,
    password TEXT,
    mod_profile TEXT,
    world_size TEXT DEFAULT 'medium',
    difficulty TEXT DEFAULT 'normal',
    evil_type TEXT DEFAULT 'random',
    seed TEXT DEFAULT '',
    world_source TEXT DEFAULT '',
    status TEXT DEFAULT 'stopped',
    pid INTEGER DEFAULT 0,
    process_generation INTEGER NOT NULL DEFAULT 0,
    start_time DATETIME,
    admin_token TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 玩家表
CREATE TABLE IF NOT EXISTS players (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL,
    ip TEXT,
    team INTEGER DEFAULT 0,
    is_banned BOOLEAN DEFAULT 0,
    room_id INTEGER DEFAULT 0,
    status TEXT DEFAULT 'offline',
    last_seen DATETIME DEFAULT CURRENT_TIMESTAMP,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 玩家会话记录表
CREATE TABLE IF NOT EXISTS player_sessions (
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
);

-- 玩家统计数据表
CREATE TABLE IF NOT EXISTS player_stats (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    player_id INTEGER NOT NULL UNIQUE,
    total_play_time INTEGER DEFAULT 0,
    login_count INTEGER DEFAULT 0,
    last_login_time DATETIME,
    last_logout_time DATETIME,
    first_seen DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE CASCADE
);

-- 玩家每日统计表
CREATE TABLE IF NOT EXISTS player_daily_stats (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    date DATE NOT NULL,
    total_players INTEGER DEFAULT 0,
    active_players INTEGER DEFAULT 0,
    new_players INTEGER DEFAULT 0,
    total_play_time INTEGER DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 操作日志表
CREATE TABLE IF NOT EXISTS operation_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id INTEGER,
    action TEXT NOT NULL,
    target_type TEXT,
    target_id INTEGER,
    details TEXT,
    ip_address TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id)
);

-- 登录失败记录（防爆破）
CREATE TABLE IF NOT EXISTS login_attempts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    username TEXT NOT NULL,
    ip_address TEXT NOT NULL,
    failed_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 定时任务表
CREATE TABLE IF NOT EXISTS scheduled_tasks (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name VARCHAR(255) NOT NULL,
    type VARCHAR(50) NOT NULL,
    enabled BOOLEAN DEFAULT 1,
    cron_expression VARCHAR(100) NOT NULL,
    params TEXT,
    description TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_run_at DATETIME,
    next_run_at DATETIME,
    last_run_status VARCHAR(20),
    last_run_error TEXT,
    run_count INTEGER DEFAULT 0,
    success_count INTEGER DEFAULT 0,
    failed_count INTEGER DEFAULT 0
);

-- 任务执行日志表
CREATE TABLE IF NOT EXISTS task_execution_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id INTEGER NOT NULL,
    status VARCHAR(20) NOT NULL,
    started_at DATETIME NOT NULL,
    finished_at DATETIME,
    duration INTEGER,
    error_message TEXT,
    output TEXT,
    FOREIGN KEY (task_id) REFERENCES scheduled_tasks(id) ON DELETE CASCADE
);

-- 创建索引
CREATE INDEX IF NOT EXISTS idx_rooms_status ON rooms(status);
CREATE INDEX IF NOT EXISTS idx_players_name ON players(name);
CREATE INDEX IF NOT EXISTS idx_players_room_id ON players(room_id);
CREATE INDEX IF NOT EXISTS idx_players_status ON players(status);
CREATE INDEX IF NOT EXISTS idx_operation_logs_user_id ON operation_logs(user_id);
CREATE INDEX IF NOT EXISTS idx_operation_logs_created_at ON operation_logs(created_at);
CREATE INDEX IF NOT EXISTS idx_login_attempts_username ON login_attempts(username);
CREATE INDEX IF NOT EXISTS idx_login_attempts_ip ON login_attempts(ip_address);
CREATE INDEX IF NOT EXISTS idx_scheduled_tasks_enabled ON scheduled_tasks(enabled);
CREATE INDEX IF NOT EXISTS idx_task_execution_logs_task_id ON task_execution_logs(task_id);
CREATE INDEX IF NOT EXISTS idx_task_execution_logs_started_at ON task_execution_logs(started_at);
CREATE INDEX IF NOT EXISTS idx_player_sessions_player_id ON player_sessions(player_id);
CREATE INDEX IF NOT EXISTS idx_player_sessions_room_id ON player_sessions(room_id);
CREATE INDEX IF NOT EXISTS idx_player_sessions_join_time ON player_sessions(join_time);
CREATE INDEX IF NOT EXISTS idx_player_stats_player_id ON player_stats(player_id);
CREATE INDEX IF NOT EXISTS idx_player_stats_total_play_time ON player_stats(total_play_time);
CREATE INDEX IF NOT EXISTS idx_player_stats_login_count ON player_stats(login_count);
CREATE INDEX IF NOT EXISTS idx_player_stats_last_login_time ON player_stats(last_login_time);
CREATE UNIQUE INDEX IF NOT EXISTS idx_player_daily_stats_date ON player_daily_stats(date);

-- 活动日志表
CREATE TABLE IF NOT EXISTS activity_logs (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT,
    room_id INTEGER,
    player_name TEXT,
    color TEXT DEFAULT 'blue',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE SET NULL
);

-- 创建活动日志索引
CREATE INDEX IF NOT EXISTS idx_activity_logs_created_at ON activity_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_activity_logs_type ON activity_logs(type);
CREATE INDEX IF NOT EXISTS idx_activity_logs_room_id ON activity_logs(room_id);

-- 外部玩家命令投递清单。命令写入游戏进程和本地 SQLite 不是同一事务，
-- 先持久化 intent/attempt，才能在进程崩溃或本地落库失败后查询并补偿。
CREATE TABLE IF NOT EXISTS player_command_outbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    room_id INTEGER,
    player_id INTEGER,
    room_name_snapshot TEXT NOT NULL DEFAULT '',
    server_type_snapshot TEXT NOT NULL DEFAULT '',
    player_name TEXT NOT NULL,
    action TEXT NOT NULL,
    command TEXT NOT NULL,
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
    -- A manual retry is a new immutable attempt. The child points at the
    -- failed parent instead of overwriting its delivery evidence.
    retry_of_id INTEGER,
    retry_confirmed BOOLEAN NOT NULL DEFAULT 0,
    retry_requested_by TEXT NOT NULL DEFAULT '',
    retry_note TEXT NOT NULL DEFAULT '',
    retry_requested_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE SET NULL,
    FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_player_command_outbox_status
    ON player_command_outbox(status, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_player_command_outbox_room
    ON player_command_outbox(room_id, created_at DESC);
CREATE UNIQUE INDEX IF NOT EXISTS idx_player_command_outbox_retry_parent
    ON player_command_outbox(retry_of_id)
    WHERE retry_of_id IS NOT NULL;

-- TShock PlayerBans tickets are numeric and durable only inside the
-- room-scoped TShock SQLite database.  Keep the panel-side identity snapshot
-- so an offline unban can still target the original ticket after the panel's
-- player row receives a new IP or display name.
CREATE TABLE IF NOT EXISTS player_tshock_ban_tickets (
    room_id INTEGER NOT NULL,
    player_id INTEGER,
    ticket_number INTEGER NOT NULL,
    identifier TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    banning_user TEXT NOT NULL DEFAULT '',
    ban_date INTEGER NOT NULL DEFAULT 0,
    database_identity TEXT NOT NULL DEFAULT '',
    captured_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    resolved_at DATETIME,
    PRIMARY KEY (room_id, ticket_number),
    FOREIGN KEY (room_id) REFERENCES rooms(id) ON DELETE CASCADE,
    FOREIGN KEY (player_id) REFERENCES players(id) ON DELETE SET NULL
);

CREATE INDEX IF NOT EXISTS idx_player_tshock_ban_tickets_player
    ON player_tshock_ban_tickets(room_id, player_id, resolved_at, ticket_number);

-- 运行态玩家收尾 marker。外部进程自然退出、玩家会话收尾和房间状态
-- 更新不是同一事务；该小表只记录已完成的 runtime identity 以及停止态
-- finalizer 是否需要重试，避免服务重启后重复统计或丢失重试意图。
CREATE TABLE IF NOT EXISTS room_runtime_finalization (
    room_id INTEGER PRIMARY KEY,
    pid INTEGER NOT NULL DEFAULT 0,
    generation INTEGER NOT NULL DEFAULT 0,
    finalized BOOLEAN NOT NULL DEFAULT 0,
    retry_required BOOLEAN NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_room_runtime_finalization_retry
    ON room_runtime_finalization(retry_required, updated_at DESC);

-- 运行中房间的存活心跳。面板定期记录最后一次确认某个房间进程（pid +
-- generation）仍在运行的时间。面板重启后进程退出时间已无从得知，收尾遗留的
-- 玩家会话时以此作为离开时间，而不是重启后被发现的时刻，避免把停机时间计入
-- 游玩时长。
CREATE TABLE IF NOT EXISTS room_runtime_heartbeats (
    room_id INTEGER PRIMARY KEY,
    pid INTEGER NOT NULL DEFAULT 0,
    generation INTEGER NOT NULL DEFAULT 0,
    seen_at DATETIME NOT NULL
);

-- 插件服表（全局唯一的TShock插件服）
CREATE TABLE IF NOT EXISTS plugin_server (
    id INTEGER PRIMARY KEY CHECK (id = 1),  -- Only one record allowed (global unique)
    name TEXT NOT NULL DEFAULT 'TShock Plugin Server',
    port INTEGER NOT NULL DEFAULT 7777,
    max_players INTEGER DEFAULT 8,
    password TEXT DEFAULT '',
    world_file TEXT DEFAULT 'plugin-test.wld',
    status TEXT DEFAULT 'stopped',          -- stopped, running
    pid INTEGER DEFAULT 0,
    start_time DATETIME,
    admin_token TEXT DEFAULT '',            -- TShock admin setup token
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 插入默认插件服配置
INSERT OR IGNORE INTO plugin_server (id, name, port, world_file)
VALUES (1, 'TShock Plugin Server', 7777, 'plugin-test.wld');

-- 备份记录表
CREATE TABLE IF NOT EXISTS backup_records (
    id TEXT PRIMARY KEY,
    file_name TEXT NOT NULL,
    room_id INTEGER NOT NULL,
    room_name TEXT NOT NULL,
    server_type TEXT NOT NULL,
    world_file TEXT DEFAULT '',
    backup_type TEXT NOT NULL DEFAULT 'full',
    note TEXT DEFAULT '',
    local_path TEXT NOT NULL,
    file_size INTEGER NOT NULL DEFAULT 0,
    checksum_sha256 TEXT DEFAULT '',
    storage_type TEXT NOT NULL DEFAULT 'local',
    remote_bucket TEXT DEFAULT '',
    remote_key TEXT DEFAULT '',
    remote_etag TEXT DEFAULT '',
    remote_url TEXT DEFAULT '',
    upload_status TEXT NOT NULL DEFAULT 'pending',
    upload_error TEXT DEFAULT '',
    uploaded_at DATETIME,
    last_verified_at DATETIME,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_backup_records_room_id ON backup_records(room_id);
CREATE INDEX IF NOT EXISTS idx_backup_records_created_at ON backup_records(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_backup_records_upload_status ON backup_records(upload_status);

-- 不再自动创建默认用户，让用户自己注册第一个管理员
