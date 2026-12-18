package storage

import (
	"database/sql"
	"fmt"
	"strings"
	"terraria-panel/models"
	"time"
)

type SQLiteRoomStorage struct {
	db *sql.DB
}

func NewSQLiteRoomStorage(db *sql.DB) *SQLiteRoomStorage {
	return &SQLiteRoomStorage{db: db}
}

type roomRowScanner interface {
	Scan(dest ...interface{}) error
}

func validateSQLiteProcessGeneration(roomID int, generation uint64) error {
	if generation > models.MaxPersistedProcessGeneration {
		return fmt.Errorf("room %d process_generation exceeds SQLite integer range", roomID)
	}
	return nil
}

func (s *SQLiteRoomStorage) supportsProcessGeneration() bool {
	return s.hasRoomColumn("process_generation")
}

// supportsWorldSource reports whether rooms.world_source exists. db.Init
// always adds it; lightweight fixtures with an older rooms table may not.
func (s *SQLiteRoomStorage) supportsWorldSource() bool {
	return s.hasRoomColumn("world_source")
}

func (s *SQLiteRoomStorage) hasRoomColumn(column string) bool {
	if s == nil || s.db == nil {
		return false
	}
	var count int
	if err := s.db.QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('rooms')
		WHERE lower(name) = ?
	`, column).Scan(&count); err != nil {
		return false
	}
	return count == 1
}

func roomSelectQuery(includeGeneration bool, includeWorldSource bool) string {
	generation := "0"
	if includeGeneration {
		generation = "COALESCE(process_generation, 0)"
	}
	worldSource := "''"
	if includeWorldSource {
		worldSource = "COALESCE(world_source, '')"
	}
	return `
		SELECT id, name, server_type, world_file, port, max_players,
		       password, mod_profile, COALESCE(world_size, 'medium'), COALESCE(difficulty, 'normal'),
		       COALESCE(evil_type, 'corruption'), COALESCE(seed, ''), ` + worldSource + `, status, pid, ` + generation + `, start_time, COALESCE(admin_token, ''), created_at, updated_at
		FROM rooms`
}

func (s *SQLiteRoomStorage) roomSelectQuery() string {
	return roomSelectQuery(s.supportsProcessGeneration(), s.supportsWorldSource())
}

func scanRoom(scanner roomRowScanner) (*models.Room, error) {
	var room models.Room
	var startTime sql.NullTime
	var generation int64
	if err := scanner.Scan(
		&room.ID, &room.Name, &room.ServerType, &room.WorldFile,
		&room.Port, &room.MaxPlayers, &room.Password, &room.ModProfile,
		&room.WorldSize, &room.Difficulty, &room.EvilType, &room.Seed, &room.WorldSource,
		&room.Status, &room.PID, &generation, &startTime, &room.AdminToken, &room.CreatedAt, &room.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if generation < 0 {
		return nil, fmt.Errorf("room %d process_generation cannot be negative", room.ID)
	}
	room.ProcessGeneration = uint64(generation)
	if startTime.Valid {
		room.StartTime = &startTime.Time
	}
	return &room, nil
}

func (s *SQLiteRoomStorage) GetAll() ([]models.Room, error) {
	query := s.roomSelectQuery() + ` ORDER BY id`
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rooms := []models.Room{}
	for rows.Next() {
		room, err := scanRoom(rows)
		if err != nil {
			return nil, err
		}
		rooms = append(rooms, *room)
	}
	return rooms, nil
}
func (s *SQLiteRoomStorage) GetByID(id int) (*models.Room, error) {
	query := s.roomSelectQuery() + ` WHERE id = ?`
	room, err := scanRoom(s.db.QueryRow(query, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return room, nil
}
func (s *SQLiteRoomStorage) Create(room *models.Room) error {
	if room == nil {
		return fmt.Errorf("room is nil")
	}
	if err := validateSQLiteProcessGeneration(room.ID, room.ProcessGeneration); err != nil {
		return err
	}
	if room.WorldSize == "" {
		room.WorldSize = "medium"
	}
	if room.Difficulty == "" {
		room.Difficulty = "normal"
	}
	if room.EvilType == "" {
		room.EvilType = "random"
	}
	columns := "name, server_type, world_file, port, max_players, password, mod_profile, world_size, difficulty, evil_type, seed, status, pid"
	args := []interface{}{
		room.Name, room.ServerType, room.WorldFile, room.Port,
		room.MaxPlayers, room.Password, room.ModProfile,
		room.WorldSize, room.Difficulty, room.EvilType, room.Seed,
		room.Status, room.PID,
	}
	if s.supportsProcessGeneration() {
		columns += ", process_generation"
		args = append(args, room.ProcessGeneration)
	}
	if room.WorldSource != "" {
		// Dropping the source would silently restore the legacy lookup that
		// lets a new world adopt a same-named world of another room.
		if !s.supportsWorldSource() {
			return fmt.Errorf("room world_source column unavailable")
		}
		columns += ", world_source"
		args = append(args, room.WorldSource)
	}
	query := `INSERT INTO rooms (` + columns + `) VALUES (?` + strings.Repeat(", ?", len(args)-1) + `)`
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	room.ID = int(id)
	room.CreatedAt = time.Now()
	room.UpdatedAt = time.Now()
	return nil
}
func (s *SQLiteRoomStorage) Update(room *models.Room) error {
	query := `
		UPDATE rooms
		SET name = ?, server_type = ?, world_file = ?, port = ?, max_players = ?,
		    password = ?, mod_profile = ?, world_size = ?, difficulty = ?, evil_type = ?, seed = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ?
	`
	_, err := s.db.Exec(
		query,
		room.Name, room.ServerType, room.WorldFile, room.Port,
		room.MaxPlayers, room.Password, room.ModProfile, room.WorldSize,
		room.Difficulty, room.EvilType, room.Seed, room.ID,
	)
	return err
}
func (s *SQLiteRoomStorage) Delete(id int) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin room delete transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`
		UPDATE players
		SET room_id = 0, status = 'offline', last_seen = CURRENT_TIMESTAMP
		WHERE room_id = ?
	`, id); err != nil {
		return fmt.Errorf("reset players for room %d: %w", id, err)
	}
	if _, err := tx.Exec(`
		UPDATE player_sessions
		SET room_name_snapshot = COALESCE(
			NULLIF(room_name_snapshot, ''),
			(SELECT name FROM rooms WHERE id = ?),
			''
		),
		server_type_snapshot = COALESCE(
			NULLIF(server_type_snapshot, ''),
			(SELECT server_type FROM rooms WHERE id = ?),
			''
		),
		room_id = NULL
		WHERE room_id = ?
	`, id, id, id); err != nil {
		return fmt.Errorf("detach player sessions from room %d: %w", id, err)
	}
	if _, err := tx.Exec(`UPDATE activity_logs SET room_id = NULL WHERE room_id = ?`, id); err != nil {
		return fmt.Errorf("detach activity logs from room %d: %w", id, err)
	}

	result, err := tx.Exec(`DELETE FROM rooms WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete room %d: %w", id, err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read deleted room count for room %d: %w", id, err)
	}
	if rowsAffected != 1 {
		return fmt.Errorf("delete room %d affected %d rows; expected exactly 1", id, rowsAffected)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit room %d deletion: %w", id, err)
	}
	return nil
}
func (s *SQLiteRoomStorage) UpdateStatus(id int, status string, pid int) error {
	if s.supportsProcessGeneration() {
		// The legacy method has no generation argument. Preserve an existing
		// active generation for compatibility, but clear it whenever the room is
		// moved to a non-active state.
		query := `UPDATE rooms SET status = ?, pid = ?,
			process_generation = CASE WHEN ? IN ('running', 'preparing') THEN process_generation ELSE 0 END,
			start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ?`
		if status != "running" && status != "preparing" {
			query = `UPDATE rooms SET status = ?, pid = ?, process_generation = 0,
				start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
			return s.execStatusUpdate(query, status, pid, id)
		}
		return s.execStatusUpdate(query, status, pid, status, id)
	}
	var query string
	if status == "running" || status == "preparing" {
		query = `UPDATE rooms SET status = ?, pid = ?, start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	} else {
		query = `UPDATE rooms SET status = ?, pid = ?, start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	}
	return s.execStatusUpdate(query, status, pid, id)
}

func (s *SQLiteRoomStorage) execStatusUpdate(query string, args ...interface{}) error {
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read room status update count: %w", err)
	}
	if rowsAffected != 1 {
		return fmt.Errorf("update room status affected %d rows; expected exactly 1", rowsAffected)
	}
	return nil
}

// UpdateStatusWithGeneration persists the complete runtime identity. It is an
// optional extension so older RoomStorage implementations can continue using
// the original PID-only method while SQLite-backed rooms use the stronger CAS.
func (s *SQLiteRoomStorage) UpdateStatusWithGeneration(id int, status string, pid int, generation uint64) error {
	if id <= 0 || pid < 0 {
		return fmt.Errorf("invalid room runtime identity id=%d pid=%d", id, pid)
	}
	if err := validateSQLiteProcessGeneration(id, generation); err != nil {
		return err
	}
	if !s.supportsProcessGeneration() {
		if generation != 0 {
			return fmt.Errorf("room %d process_generation column unavailable", id)
		}
		return s.UpdateStatus(id, status, pid)
	}
	query := `UPDATE rooms SET status = ?, pid = ?, process_generation = ?,
		start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	if status != "running" && status != "preparing" {
		query = `UPDATE rooms SET status = ?, pid = ?, process_generation = ?,
			start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	}
	return s.execStatusUpdate(query, status, pid, int64(generation), id)
}

// UpdateStatusIfCurrent performs a compare-and-swap on the room runtime
// identity. A false result means the row still exists but no longer has the
// expected status/PID; callers must reload it and must not overwrite it.
func (s *SQLiteRoomStorage) UpdateStatusIfCurrent(id int, expectedStatus string, expectedPID int, status string, pid int) (bool, error) {
	if id <= 0 {
		return false, fmt.Errorf("invalid room id %d", id)
	}
	if expectedPID < 0 || pid < 0 {
		return false, fmt.Errorf("room %d runtime PID cannot be negative", id)
	}
	if s.supportsProcessGeneration() {
		var query string
		if status == "running" || status == "preparing" {
			query = `UPDATE rooms SET status = ?, pid = ?, start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ?`
		} else {
			query = `UPDATE rooms SET status = ?, pid = ?, process_generation = 0, start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ?`
		}
		return s.execConditionalStatusUpdate(query, status, pid, id, expectedStatus, expectedPID)
	}
	var query string
	if status == "running" || status == "preparing" {
		query = `UPDATE rooms SET status = ?, pid = ?, start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ?`
	} else {
		query = `UPDATE rooms SET status = ?, pid = ?, start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ?`
	}
	return s.execConditionalStatusUpdate(query, status, pid, id, expectedStatus, expectedPID)
}

func (s *SQLiteRoomStorage) execConditionalStatusUpdate(query string, args ...interface{}) (bool, error) {
	result, err := s.db.Exec(query, args...)
	if err != nil {
		return false, err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read conditional room status update count: %w", err)
	}
	if rowsAffected > 1 {
		return false, fmt.Errorf("conditional room status update affected %d rows", rowsAffected)
	}
	return rowsAffected == 1, nil
}

// UpdateStatusIfCurrentWithGeneration compares both the persisted PID and the
// process generation before changing a room's runtime state.
func (s *SQLiteRoomStorage) UpdateStatusIfCurrentWithGeneration(
	id int,
	expectedStatus string,
	expectedPID int,
	expectedGeneration uint64,
	status string,
	pid int,
	generation uint64,
) (bool, error) {
	if id <= 0 || expectedPID < 0 || pid < 0 {
		return false, fmt.Errorf("invalid room runtime identity")
	}
	if err := validateSQLiteProcessGeneration(id, expectedGeneration); err != nil {
		return false, err
	}
	if err := validateSQLiteProcessGeneration(id, generation); err != nil {
		return false, err
	}
	if !s.supportsProcessGeneration() {
		if expectedGeneration != 0 || generation != 0 {
			return false, fmt.Errorf("room %d process_generation column unavailable", id)
		}
		return s.UpdateStatusIfCurrent(id, expectedStatus, expectedPID, status, pid)
	}
	var query string
	if status == "running" || status == "preparing" {
		query = `UPDATE rooms SET status = ?, pid = ?, process_generation = ?, start_time = COALESCE(start_time, CURRENT_TIMESTAMP), updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ? AND process_generation = ?`
	} else {
		query = `UPDATE rooms SET status = ?, pid = ?, process_generation = ?, start_time = NULL, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = ? AND pid = ? AND process_generation = ?`
	}
	return s.execConditionalStatusUpdate(query, status, pid, int64(generation), id, expectedStatus, expectedPID, int64(expectedGeneration))
}

func (s *SQLiteRoomStorage) UpdateAdminToken(id int, token string) error {
	query := `UPDATE rooms SET admin_token = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`
	_, err := s.db.Exec(query, token, id)
	return err
}
