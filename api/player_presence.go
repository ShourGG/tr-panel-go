package api

import (
	"database/sql"
	"strconv"
)

// livePlayerPresenceSQL is the one definition of "player P is online in room
// R" behind every online count and flag: GET /rooms, /stats/overview,
// /stats/distribution, /stats/players and /players (and so the dashboard). It
// yields distinct (room_id, player_id) rows.
//
// The players table keeps a single presence row per player name that only
// remembers the latest room, so it cannot represent a room switch whose leave
// is read after the next join, or same-named players in two rooms. Presence
// therefore comes from open sessions whose room exists and is running or
// preparing. A player without any such session still counts in the room of a
// presence row marked online (rows written before session tracking), but only
// while that room is running or preparing as well.
//
// Open sessions and online presence rows of stopped or deleted rooms are
// leftovers (v1.0.0 never closed sessions on stop, a finalizer can fail after
// the stopped state was saved, a join can be read just after a stop) and are
// ignored as if they did not exist. In-progress play time
// (activeSessionPlayTimeSQL), activity (loadStatsSessions) and the room a
// player is shown in and acted on (playerLiveRoomSQL) use the same rule.
const livePlayerPresenceSQL = `
		SELECT live_session.room_id AS room_id, live_session.player_id AS player_id
		FROM player_sessions live_session
		JOIN rooms live_room ON live_room.id = live_session.room_id
		WHERE live_session.leave_time IS NULL
			AND live_room.status IN ` + liveRoomStatusesSQL + `
		UNION
		SELECT presence_player.room_id AS room_id, presence_player.id AS player_id
		FROM players presence_player
		JOIN rooms presence_room ON presence_room.id = presence_player.room_id
		WHERE presence_player.status = 'online'
			AND presence_room.status IN ` + liveRoomStatusesSQL + `
			AND NOT EXISTS (
				SELECT 1 FROM player_sessions other_session
				JOIN rooms other_room ON other_room.id = other_session.room_id
				WHERE other_session.player_id = presence_player.id AND other_session.leave_time IS NULL
					AND other_room.status IN ` + liveRoomStatusesSQL + `
			)`

// liveRoomStatusesSQL lists the room statuses in which a room's open sessions
// are live, for "status IN ...".
const liveRoomStatusesSQL = `('running', 'preparing')`

// playerLiveRoomSQL is the room of the newest live session (an open session
// in a running or preparing room) of the player row aliased p, or NULL. It is
// the room a player online by livePlayerPresenceSQL is shown in and acted on:
// the players row only remembers the room of the latest join it saw, which
// lags behind a room switch whose leave is read after the next join and is
// shared by same-named players in two rooms.
const playerLiveRoomSQL = `(
		SELECT newest_live_session.room_id
		FROM player_sessions newest_live_session
		JOIN rooms newest_live_room ON newest_live_room.id = newest_live_session.room_id
		WHERE newest_live_session.player_id = p.id AND newest_live_session.leave_time IS NULL
			AND newest_live_room.status IN ` + liveRoomStatusesSQL + `
		ORDER BY julianday(newest_live_session.join_time) DESC, newest_live_session.id DESC
		LIMIT 1
	)`

// playerActionRoomSQL is the room kick, ban and unban act on for the player
// row aliased p when the request names no room, the room the unfiltered player
// list shows them in: the room of their newest live session, else the last
// room of the players row.
const playerActionRoomSQL = `COALESCE(` + playerLiveRoomSQL + `, p.room_id, 0)`

// playerActionRoomForSQL is the room kick, ban and unban act on for the player
// row aliased p when the request names the room roomID, the room of the list
// row the action was clicked in: that room while the player is online in it,
// else playerActionRoomSQL. The online list of one room shows a player in that
// room even when their newest live session is elsewhere (two same-named people
// in two rooms), so the action must go to the room the row shows. Callers
// compare the result with roomID and refuse the action when they differ.
// roomID <= 0 (no room named) is playerActionRoomSQL. The room is an integer,
// so it is written into the SQL text.
func playerActionRoomForSQL(roomID int) string {
	if roomID <= 0 {
		return playerActionRoomSQL
	}
	room := strconv.Itoa(roomID)
	return `(CASE WHEN ` + playerPresentInRoomSQL("p.id", room) + ` THEN ` + room + ` ELSE ` + playerActionRoomSQL + ` END)`
}

// playerPresentInRoomSQL is an SQL condition that holds when the player
// playerID is online in the room roomID (livePlayerPresenceSQL); both
// arguments are SQL expressions.
func playerPresentInRoomSQL(playerID string, roomID string) string {
	return `EXISTS (
		SELECT 1 FROM (` + livePlayerPresenceSQL + `
		) player_presence_row
		WHERE player_presence_row.player_id = ` + playerID + ` AND player_presence_row.room_id = ` + roomID + `
	)`
}

// playerPresenceCTE names the shared predicate for a WITH clause:
// player_presence(room_id, player_id) has a row per room a player is online
// in, online_player(player_id) a row per online player. Totals count
// online_player, so a player online in two rooms (two same-named people) is
// one online player but counts in each room.
const playerPresenceCTE = `
	player_presence AS (` + livePlayerPresenceSQL + `
	),
	online_player AS (SELECT DISTINCT player_id FROM player_presence)`

func countOnlinePlayers(database *sql.DB) (int, error) {
	if database == nil {
		return 0, nil
	}
	var count int
	err := database.QueryRow(`WITH ` + playerPresenceCTE + ` SELECT COUNT(*) FROM online_player`).Scan(&count)
	return count, err
}

func queryRoomOnlinePlayerCounts(database *sql.DB) (map[int]int, error) {
	counts := make(map[int]int)
	if database == nil {
		return counts, nil
	}
	rows, err := database.Query(`WITH ` + playerPresenceCTE + `
		SELECT room_id, COUNT(DISTINCT player_id)
		FROM player_presence
		GROUP BY room_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var roomID, count int
		if err := rows.Scan(&roomID, &count); err != nil {
			return nil, err
		}
		counts[roomID] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}
