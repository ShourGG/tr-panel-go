package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"terraria-panel/db"

	"github.com/gin-gonic/gin"
)

func TestGetPlayerCommandOutboxListsAndFiltersWithoutMutation(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxAdminList", false)
	rows := []struct {
		status     string
		resolution string
		command    string
		attempts   int
		lastError  string
	}{
		{status: playerCommandOutboxUncertain, command: "/ban add OutboxAdminList", attempts: 2, lastError: "write outcome unknown"},
		{status: playerCommandOutboxFailed, command: "kick OutboxAdminList", attempts: 1, lastError: "not running"},
		{status: playerCommandOutboxUncertain, resolution: PlayerCommandOutboxResolutionDeferred, command: "kick OutboxAdminList", attempts: 3, lastError: "deferred"},
	}
	for _, row := range rows {
		if _, err := db.DB.Exec(`
			INSERT INTO player_command_outbox (
				room_id, player_id, room_name_snapshot, server_type_snapshot,
				player_name, action, command, status, dispatch_outcome, attempts, last_error,
				reconciliation_status, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, 'kick', ?, ?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.room.ServerType,
			fixture.playerName, row.command, row.status, playerCommandOutboxDispatchOutcomeForStatus(row.status), row.attempts, row.lastError, row.resolution); err != nil {
			t.Fatalf("insert outbox list fixture: %v", err)
		}
	}

	router := gin.New()
	router.GET("/player-command-outbox", GetPlayerCommandOutbox)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, httptest.NewRequest(http.MethodGet,
		"/player-command-outbox?status=uncertain&resolution=unresolved&page=1&pageSize=10", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("list outbox status=%d body=%s", response.Code, response.Body.String())
	}
	var envelope struct {
		Success bool `json:"success"`
		Data    struct {
			Items []PlayerCommandOutboxItem `json:"items"`
			Total int                       `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode list outbox response: %v", err)
	}
	if !envelope.Success || envelope.Data.Total != 1 || len(envelope.Data.Items) != 1 {
		t.Fatalf("unexpected filtered outbox response: %s", response.Body.String())
	}
	item := envelope.Data.Items[0]
	if item.Status != playerCommandOutboxUncertain || item.ReconciliationStatus != "" || item.Attempts != 2 || item.Command != "/ban add OutboxAdminList" {
		t.Fatalf("unexpected filtered outbox item: %#v", item)
	}
	var status string
	var attempts int
	if err := db.DB.QueryRow(`SELECT status, attempts FROM player_command_outbox WHERE command = ?`, item.Command).Scan(&status, &attempts); err != nil {
		t.Fatalf("re-read outbox after GET: %v", err)
	}
	if status != playerCommandOutboxUncertain || attempts != 2 {
		t.Fatalf("GET mutated outbox status=%q attempts=%d", status, attempts)
	}
}

func TestParsePlayerCommandOutboxPaginationAvoidsMaxIntOverflow(t *testing.T) {
	parse := func(rawQuery string) (playerCommandOutboxListFilter, error) {
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest(http.MethodGet, "/player-command-outbox?"+rawQuery, nil)
		return parsePlayerCommandOutboxListFilter(context)
	}

	filter, err := parse("page=1&pageSize=1")
	if err != nil {
		t.Fatalf("pageSize=1 was rejected: %v", err)
	}
	if filter.Page != 1 || filter.PageSize != 1 || filter.Offset != 0 {
		t.Fatalf("pageSize=1 filter=%+v, want page=1/pageSize=1/offset=0", filter)
	}

	maxInt := int(^uint(0) >> 1)
	filter, err = parse(fmt.Sprintf("page=%d&pageSize=1", maxInt))
	if err != nil {
		t.Fatalf("maximum page with pageSize=1 was rejected: %v", err)
	}
	if filter.Offset != maxInt-1 {
		t.Fatalf("maximum-page offset=%d, want %d", filter.Offset, maxInt-1)
	}

	if _, err := parse(fmt.Sprintf("page=%d&pageSize=%d", maxInt, maxPlayerCommandOutboxPageSize)); err == nil {
		t.Fatal("overflowing page offset was accepted")
	}
}

func TestResolvePlayerCommandOutboxRequiresNoteAndPreservesRuntimeState(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxAdminResolve", false)
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, room_name_snapshot, server_type_snapshot,
			player_name, action, command, status, dispatch_outcome, attempts, last_error
		) VALUES (?, ?, ?, ?, ?, 'ban', '/ban add OutboxAdminResolve contract', ?, ?, 1, 'local mutation failed')
	`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.room.ServerType,
		fixture.playerName, playerCommandOutboxLocalPersistFailed, playerCommandOutboxDispatchOutcomeForStatus(playerCommandOutboxLocalPersistFailed))
	if err != nil {
		t.Fatalf("insert outbox resolve fixture: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read outbox resolve id: %v", err)
	}

	router := gin.New()
	router.POST("/player-command-outbox/:id/resolve", func(c *gin.Context) {
		c.Set("username", "qa-operator")
		ResolvePlayerCommandOutbox(c)
	})
	missingNote := httptest.NewRecorder()
	router.ServeHTTP(missingNote, httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/resolve", id), strings.NewReader(`{"resolution":"confirmed_applied"}`)))
	if missingNote.Code != http.StatusBadRequest {
		t.Fatalf("missing-note status=%d body=%s", missingNote.Code, missingNote.Body.String())
	}

	request := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/resolve", id),
		strings.NewReader(`{"resolution":"confirmed_applied","note":"verified on isolated server"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("resolve outbox status=%d body=%s", response.Code, response.Body.String())
	}
	var envelope struct {
		Success bool                    `json:"success"`
		Data    PlayerCommandOutboxItem `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode resolve response: %v", err)
	}
	if !envelope.Success || envelope.Data.Status != playerCommandOutboxLocalPersistFailed ||
		envelope.Data.ReconciliationStatus != PlayerCommandOutboxResolutionConfirmedApplied ||
		envelope.Data.ReconciledBy != "qa-operator" || envelope.Data.ReconciliationNote != "verified on isolated server" {
		t.Fatalf("unexpected resolved outbox item: %#v", envelope.Data)
	}
	var status, resolution, note, operator string
	if err := db.DB.QueryRow(`
		SELECT status, reconciliation_status, reconciliation_note, reconciled_by
		FROM player_command_outbox WHERE id = ?
	`, id).Scan(&status, &resolution, &note, &operator); err != nil {
		t.Fatalf("read resolved outbox row: %v", err)
	}
	if status != playerCommandOutboxLocalPersistFailed || resolution != PlayerCommandOutboxResolutionConfirmedApplied || note != "verified on isolated server" || operator != "qa-operator" {
		t.Fatalf("unexpected persisted reconciliation: status=%q resolution=%q note=%q operator=%q", status, resolution, note, operator)
	}
	var banned bool
	if err := db.DB.QueryRow(`SELECT is_banned FROM players WHERE id = ?`, fixture.playerID).Scan(&banned); err != nil {
		t.Fatalf("read player state after reconciliation: %v", err)
	}
	if banned {
		t.Fatal("metadata-only reconciliation unexpectedly changed player state")
	}

	second := httptest.NewRecorder()
	secondRequest := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/resolve", id),
		strings.NewReader(`{"resolution":"deferred","note":"second decision"}`))
	secondRequest.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(second, secondRequest)
	if second.Code != http.StatusConflict {
		t.Fatalf("duplicate reconciliation status=%d body=%s", second.Code, second.Body.String())
	}
}

func TestResolvePlayerCommandOutboxRejectsInFlightStates(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxAdminInFlight", false)
	for _, state := range []string{
		playerCommandOutboxPending,
		playerCommandOutboxDispatching,
		playerCommandOutboxSent,
	} {
		result, err := db.DB.Exec(`
			INSERT INTO player_command_outbox (
				room_id, player_id, room_name_snapshot, server_type_snapshot,
				player_name, action, command, status, dispatch_outcome, attempts
			) VALUES (?, ?, ?, ?, ?, 'kick', ?, ?, ?, 1)
		`, fixture.room.ID, fixture.playerID, fixture.room.Name, fixture.room.ServerType,
			fixture.playerName, "kick OutboxAdminInFlight "+state, state, playerCommandOutboxDispatchOutcomeForStatus(state))
		if err != nil {
			t.Fatalf("insert %s outbox fixture: %v", state, err)
		}
		id, err := result.LastInsertId()
		if err != nil {
			t.Fatalf("read %s outbox id: %v", state, err)
		}

		router := gin.New()
		router.POST("/player-command-outbox/:id/resolve", func(c *gin.Context) {
			c.Set("username", "qa-operator")
			ResolvePlayerCommandOutbox(c)
		})
		request := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/player-command-outbox/%d/resolve", id),
			strings.NewReader(`{"resolution":"confirmed_not_applied","note":"in-flight must be recovered first"}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		if response.Code != http.StatusConflict {
			t.Fatalf("%s resolution status=%d body=%s", state, response.Code, response.Body.String())
		}
		var resolution string
		if err := db.DB.QueryRow(`SELECT COALESCE(reconciliation_status, '') FROM player_command_outbox WHERE id = ?`, id).Scan(&resolution); err != nil {
			t.Fatalf("read %s resolution: %v", state, err)
		}
		if resolution != "" {
			t.Fatalf("%s in-flight state was annotated before recovery: %q", state, resolution)
		}
	}
}

func TestResolvePlayerCommandOutboxRejectsCompletedRows(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxAdminCompleted", false)
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, player_name, action, command, status, dispatch_outcome
		) VALUES (?, ?, ?, 'kick', 'kick OutboxAdminCompleted', ?, ?)
	`, fixture.room.ID, fixture.playerID, fixture.playerName, playerCommandOutboxCompleted, playerCommandOutboxDispatchOutcomeForStatus(playerCommandOutboxCompleted))
	if err != nil {
		t.Fatalf("insert completed outbox fixture: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read completed outbox id: %v", err)
	}
	router := gin.New()
	router.POST("/player-command-outbox/:id/resolve", func(c *gin.Context) {
		c.Set("username", "qa-operator")
		ResolvePlayerCommandOutbox(c)
	})
	request := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/resolve", id),
		strings.NewReader(`{"resolution":"confirmed_not_applied","note":"checked"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("completed reconciliation status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestResolvePlayerCommandOutboxRejectsResolutionContradictingDeliveryEvidence(t *testing.T) {
	tests := []struct {
		name       string
		status     string
		resolution string
	}{
		{
			name:       "known failure cannot be confirmed applied",
			status:     playerCommandOutboxFailed,
			resolution: PlayerCommandOutboxResolutionConfirmedApplied,
		},
		{
			name:       "completed runtime write cannot be confirmed not applied",
			status:     playerCommandOutboxLocalPersistFailed,
			resolution: PlayerCommandOutboxResolutionConfirmedNotApplied,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxEvidenceConflict", false)
			result, err := db.DB.Exec(`
				INSERT INTO player_command_outbox (
					room_id, player_id, player_name, action, command,
					status, dispatch_outcome, attempts
				) VALUES (?, ?, ?, 'kick', 'kick OutboxEvidenceConflict', ?, ?, 1)
			`, fixture.room.ID, fixture.playerID, fixture.playerName, test.status,
				playerCommandOutboxDispatchOutcomeForStatus(test.status))
			if err != nil {
				t.Fatalf("insert contradictory-resolution fixture: %v", err)
			}
			id, err := result.LastInsertId()
			if err != nil {
				t.Fatalf("read contradictory-resolution id: %v", err)
			}

			router := gin.New()
			router.POST("/player-command-outbox/:id/resolve", func(c *gin.Context) {
				c.Set("username", "qa-operator")
				ResolvePlayerCommandOutbox(c)
			})
			request := httptest.NewRequest(http.MethodPost,
				fmt.Sprintf("/player-command-outbox/%d/resolve", id),
				strings.NewReader(fmt.Sprintf(`{"resolution":%q,"note":"must match durable evidence"}`, test.resolution)))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "投递证据矛盾") {
				t.Fatalf("contradictory resolution status=%d body=%s", response.Code, response.Body.String())
			}

			var resolution, note, operator string
			var reconciledAt sql.NullString
			if err := db.DB.QueryRow(`
				SELECT COALESCE(reconciliation_status, ''), COALESCE(reconciliation_note, ''),
				       COALESCE(reconciled_by, ''), reconciled_at
				FROM player_command_outbox WHERE id = ?
			`, id).Scan(&resolution, &note, &operator, &reconciledAt); err != nil {
				t.Fatalf("read rejected reconciliation metadata: %v", err)
			}
			if resolution != "" || note != "" || operator != "" || reconciledAt.Valid {
				t.Fatalf("rejected reconciliation mutated metadata: resolution=%q note=%q operator=%q at=%v", resolution, note, operator, reconciledAt.Valid)
			}
		})
	}
}

func TestResolvePlayerCommandOutboxRejectsKnownFailureWithDeliveryEvidence(t *testing.T) {
	for _, test := range []struct {
		name        string
		writtenByte int
		sentAt      any
	}{
		{name: "partial write", writtenByte: 1, sentAt: nil},
		{name: "sent timestamp", sentAt: "2026-08-30 01:00:00"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxFailedEvidence", false)
			result, err := db.DB.Exec(`
				INSERT INTO player_command_outbox (
					room_id, player_id, player_name, action, command,
					status, dispatch_outcome, written_bytes, sent_at, attempts
				) VALUES (?, ?, ?, 'kick', 'kick OutboxFailedEvidence', ?, ?, ?, ?, 1)
			`, fixture.room.ID, fixture.playerID, fixture.playerName,
				playerCommandOutboxFailed, playerCommandOutboxDispatchKnownFailure,
				test.writtenByte, test.sentAt)
			if err != nil {
				t.Fatalf("insert failed-evidence fixture: %v", err)
			}
			id, err := result.LastInsertId()
			if err != nil {
				t.Fatalf("read failed-evidence id: %v", err)
			}

			router := gin.New()
			router.POST("/player-command-outbox/:id/resolve", func(c *gin.Context) {
				c.Set("username", "qa-operator")
				ResolvePlayerCommandOutbox(c)
			})
			request := httptest.NewRequest(http.MethodPost,
				fmt.Sprintf("/player-command-outbox/%d/resolve", id),
				strings.NewReader(`{"resolution":"confirmed_not_applied","note":"must reject contradictory delivery evidence"}`))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)
			if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "投递证据") {
				t.Fatalf("failed-evidence resolve status=%d body=%s", response.Code, response.Body.String())
			}

			var resolution, note string
			if err := db.DB.QueryRow(`
				SELECT COALESCE(reconciliation_status, ''), COALESCE(reconciliation_note, '')
				FROM player_command_outbox WHERE id = ?
			`, id).Scan(&resolution, &note); err != nil {
				t.Fatalf("read rejected failed-evidence metadata: %v", err)
			}
			if resolution != "" || note != "" {
				t.Fatalf("failed-evidence rejection mutated reconciliation: resolution=%q note=%q", resolution, note)
			}
		})
	}
}

func TestValidatePlayerCommandOutboxResolutionEvidenceAllowsSupportedMatrix(t *testing.T) {
	tests := []struct {
		status     string
		resolution string
	}{
		{status: playerCommandOutboxFailed, resolution: PlayerCommandOutboxResolutionConfirmedNotApplied},
		{status: playerCommandOutboxFailed, resolution: PlayerCommandOutboxResolutionDeferred},
		{status: playerCommandOutboxUncertain, resolution: PlayerCommandOutboxResolutionConfirmedApplied},
		{status: playerCommandOutboxUncertain, resolution: PlayerCommandOutboxResolutionConfirmedNotApplied},
		{status: playerCommandOutboxUncertain, resolution: PlayerCommandOutboxResolutionDeferred},
		{status: playerCommandOutboxLocalPersistFailed, resolution: PlayerCommandOutboxResolutionConfirmedApplied},
		{status: playerCommandOutboxLocalPersistFailed, resolution: PlayerCommandOutboxResolutionDeferred},
	}
	for _, test := range tests {
		if err := validatePlayerCommandOutboxResolutionEvidence(
			test.status, playerCommandOutboxDispatchOutcomeForStatus(test.status), test.resolution,
		); err != nil {
			t.Fatalf("status=%q resolution=%q rejected: %v", test.status, test.resolution, err)
		}
	}
}

func TestResolvePlayerCommandOutboxRequiresAuthenticatedOperatorIdentity(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxAdminIdentity", false)
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, player_name, action, command, status, dispatch_outcome
		) VALUES (?, ?, ?, 'kick', 'kick OutboxAdminIdentity', ?, ?)
	`, fixture.room.ID, fixture.playerID, fixture.playerName, playerCommandOutboxUncertain, playerCommandOutboxDispatchOutcomeForStatus(playerCommandOutboxUncertain))
	if err != nil {
		t.Fatalf("insert operator identity fixture: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read operator identity fixture id: %v", err)
	}
	router := gin.New()
	router.POST("/player-command-outbox/:id/resolve", ResolvePlayerCommandOutbox)
	request := httptest.NewRequest(http.MethodPost,
		fmt.Sprintf("/player-command-outbox/%d/resolve", id),
		strings.NewReader(`{"resolution":"deferred","note":"operator identity required"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("missing operator identity status=%d body=%s", response.Code, response.Body.String())
	}
	var resolution string
	if err := db.DB.QueryRow(`SELECT COALESCE(reconciliation_status, '') FROM player_command_outbox WHERE id = ?`, id).Scan(&resolution); err != nil {
		t.Fatalf("read unresolved operator fixture: %v", err)
	}
	if resolution != "" {
		t.Fatalf("missing operator identity mutated reconciliation status=%q", resolution)
	}
}

func TestQueryPlayerCommandOutboxRejectsNegativeIdentityIDs(t *testing.T) {
	fixture := newCommandPlayerContractFixture(t, "tshock", "offline", "OutboxCorruptIDs", false)
	result, err := db.DB.Exec(`
		INSERT INTO player_command_outbox (
			room_id, player_id, player_name, action, command, status, dispatch_outcome
		) VALUES (-1, -2, ?, 'kick', 'kick OutboxCorruptIDs', ?, ?)
	`, fixture.playerName, playerCommandOutboxFailed, playerCommandOutboxDispatchOutcomeForStatus(playerCommandOutboxFailed))
	if err != nil {
		t.Fatalf("insert corrupt outbox fixture: %v", err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("read corrupt outbox id: %v", err)
	}
	if _, err := queryPlayerCommandOutboxItem(id); err == nil || !strings.Contains(err.Error(), "room_id") {
		t.Fatalf("negative outbox identity was accepted: %v", err)
	}

	// Verify the second identity field is checked independently as well.
	if _, err := db.DB.Exec(`UPDATE player_command_outbox SET room_id = NULL, player_id = -2 WHERE id = ?`, id); err != nil {
		t.Fatalf("rewrite corrupt player_id fixture: %v", err)
	}
	if _, err := queryPlayerCommandOutboxItem(id); err == nil || !strings.Contains(err.Error(), "player_id") {
		t.Fatalf("negative player_id was accepted: %v", err)
	}
}
