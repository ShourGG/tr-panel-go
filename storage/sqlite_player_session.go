package storage

import (
	"database/sql"
	"terraria-panel/models"
	"time"
)

type PlayerSessionStorage interface {
	Create(session *models.PlayerSession) error
	GetByID(id int) (*models.PlayerSession, error)
	GetByPlayerID(playerID int, limit, offset int) ([]*models.PlayerSession, int, error)
	GetActiveSession(playerID, roomID int) (*models.PlayerSession, error)
	UpdateLeaveTime(id int, leaveTime time.Time, duration int) error
	GetAll(limit, offset int) ([]*models.PlayerSession, int, error)
	Delete(id int) error
}

// ActivePlayerSessionCloser is implemented by stores that can claim a live
// session atomically.  A leave event may race with room shutdown finalization;
// callers must only add play-time statistics when this method reports claimed
// == true.
type ActivePlayerSessionCloser interface {
	UpdateLeaveTimeIfActive(id int, leaveTime time.Time, duration int) (claimed bool, err error)
}
type SQLitePlayerSessionStorage struct {
	db *sql.DB
}

func NewSQLitePlayerSessionStorage(db *sql.DB) *SQLitePlayerSessionStorage {
	return &SQLitePlayerSessionStorage{db: db}
}
func (s *SQLitePlayerSessionStorage) Create(session *models.PlayerSession) error {
	query := `
		INSERT INTO player_sessions (
			player_id, room_id, room_name_snapshot, server_type_snapshot,
			join_time, leave_time, duration, ip_address
		)
		VALUES (
			?, ?,
			COALESCE((SELECT name FROM rooms WHERE id = ?), ''),
			COALESCE((SELECT server_type FROM rooms WHERE id = ?), ''),
			?, ?, ?, ?
		)
	`
	result, err := s.db.Exec(query,
		session.PlayerID,
		session.RoomID,
		session.RoomID,
		session.RoomID,
		session.JoinTime,
		session.LeaveTime,
		session.Duration,
		session.IPAddress,
	)
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	session.ID = int(id)
	return nil
}
func (s *SQLitePlayerSessionStorage) GetByID(id int) (*models.PlayerSession, error) {
	query := `
		SELECT ps.id, ps.player_id, COALESCE(p.name, ''), COALESCE(ps.room_id, 0),
			COALESCE(r.name, ps.room_name_snapshot, ''),
			ps.join_time, ps.leave_time, ps.duration, ps.ip_address, ps.created_at
		FROM player_sessions ps
		LEFT JOIN players p ON ps.player_id = p.id
		LEFT JOIN rooms r ON ps.room_id = r.id
		WHERE ps.id = ?
	`
	session := &models.PlayerSession{}
	err := s.db.QueryRow(query, id).Scan(
		&session.ID,
		&session.PlayerID,
		&session.PlayerName,
		&session.RoomID,
		&session.RoomName,
		&session.JoinTime,
		&session.LeaveTime,
		&session.Duration,
		&session.IPAddress,
		&session.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}
func (s *SQLitePlayerSessionStorage) GetByPlayerID(playerID int, limit, offset int) ([]*models.PlayerSession, int, error) {
	var total int
	countQuery := `SELECT COUNT(*) FROM player_sessions WHERE player_id = ?`
	err := s.db.QueryRow(countQuery, playerID).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	query := `
		SELECT ps.id, ps.player_id, COALESCE(p.name, ''), COALESCE(ps.room_id, 0),
			COALESCE(r.name, ps.room_name_snapshot, ''),
			ps.join_time, ps.leave_time, ps.duration, ps.ip_address, ps.created_at
		FROM player_sessions ps
		LEFT JOIN players p ON ps.player_id = p.id
		LEFT JOIN rooms r ON ps.room_id = r.id
		WHERE ps.player_id = ?
		ORDER BY julianday(ps.join_time) DESC, ps.id DESC
		LIMIT ? OFFSET ?
	`
	rows, err := s.db.Query(query, playerID, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	sessions := []*models.PlayerSession{}
	for rows.Next() {
		session := &models.PlayerSession{}
		err := rows.Scan(
			&session.ID,
			&session.PlayerID,
			&session.PlayerName,
			&session.RoomID,
			&session.RoomName,
			&session.JoinTime,
			&session.LeaveTime,
			&session.Duration,
			&session.IPAddress,
			&session.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		sessions = append(sessions, session)
	}
	return sessions, total, nil
}
func (s *SQLitePlayerSessionStorage) GetActiveSession(playerID, roomID int) (*models.PlayerSession, error) {
	query := `
		SELECT ps.id, ps.player_id, COALESCE(p.name, ''), COALESCE(ps.room_id, 0),
			COALESCE(r.name, ps.room_name_snapshot, ''),
			ps.join_time, ps.leave_time, ps.duration, ps.ip_address, ps.created_at
		FROM player_sessions ps
		LEFT JOIN players p ON ps.player_id = p.id
		LEFT JOIN rooms r ON ps.room_id = r.id
		WHERE ps.player_id = ? AND ps.room_id = ? AND ps.leave_time IS NULL
		ORDER BY julianday(ps.join_time) DESC, ps.id DESC
		LIMIT 1
	`
	session := &models.PlayerSession{}
	err := s.db.QueryRow(query, playerID, roomID).Scan(
		&session.ID,
		&session.PlayerID,
		&session.PlayerName,
		&session.RoomID,
		&session.RoomName,
		&session.JoinTime,
		&session.LeaveTime,
		&session.Duration,
		&session.IPAddress,
		&session.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return session, nil
}
func (s *SQLitePlayerSessionStorage) UpdateLeaveTime(id int, leaveTime time.Time, duration int) error {
	query := `
		UPDATE player_sessions
		SET leave_time = ?, duration = ?
		WHERE id = ?
	`
	_, err := s.db.Exec(query, leaveTime, duration, id)
	return err
}

// UpdateLeaveTimeIfActive closes a session only while it is still open and
// returns whether this caller won the close race.  The conditional predicate
// is the idempotence boundary shared with room-level finalization.
func (s *SQLitePlayerSessionStorage) UpdateLeaveTimeIfActive(id int, leaveTime time.Time, duration int) (bool, error) {
	if id <= 0 {
		return false, nil
	}
	result, err := s.db.Exec(`
		UPDATE player_sessions
		SET leave_time = ?, duration = ?
		WHERE id = ? AND leave_time IS NULL
	`, leaveTime, duration, id)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows == 1, nil
}
func (s *SQLitePlayerSessionStorage) GetAll(limit, offset int) ([]*models.PlayerSession, int, error) {
	var total int
	countQuery := `SELECT COUNT(*) FROM player_sessions`
	err := s.db.QueryRow(countQuery).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	query := `
		SELECT ps.id, ps.player_id, COALESCE(p.name, ''), COALESCE(ps.room_id, 0),
			COALESCE(r.name, ps.room_name_snapshot, ''),
			ps.join_time, ps.leave_time, ps.duration, ps.ip_address, ps.created_at
		FROM player_sessions ps
		LEFT JOIN players p ON ps.player_id = p.id
		LEFT JOIN rooms r ON ps.room_id = r.id
		ORDER BY julianday(ps.join_time) DESC, ps.id DESC
		LIMIT ? OFFSET ?
	`
	rows, err := s.db.Query(query, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	sessions := []*models.PlayerSession{}
	for rows.Next() {
		session := &models.PlayerSession{}
		err := rows.Scan(
			&session.ID,
			&session.PlayerID,
			&session.PlayerName,
			&session.RoomID,
			&session.RoomName,
			&session.JoinTime,
			&session.LeaveTime,
			&session.Duration,
			&session.IPAddress,
			&session.CreatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		sessions = append(sessions, session)
	}
	return sessions, total, nil
}
func (s *SQLitePlayerSessionStorage) Delete(id int) error {
	query := `DELETE FROM player_sessions WHERE id = ?`
	_, err := s.db.Exec(query, id)
	return err
}
