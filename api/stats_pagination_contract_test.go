package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestStatsPageOffsetAvoidsIntegerOverflow(t *testing.T) {
	maxInt := int(^uint(0) >> 1)

	offset, err := statsPageOffset(1, 1)
	if err != nil || offset != 0 {
		t.Fatalf("first page offset=%d err=%v, want 0/nil", offset, err)
	}

	offset, err = statsPageOffset(maxInt, 1)
	if err != nil || offset != maxInt-1 {
		t.Fatalf("maximum page with size 1 offset=%d err=%v, want %d/nil", offset, err, maxInt-1)
	}

	if _, err := statsPageOffset(maxInt, 100); err == nil {
		t.Fatal("overflowing page offset was accepted")
	}
	if _, err := statsPageOffset(0, 20); err == nil {
		t.Fatal("zero page was accepted")
	}
	if _, err := statsPageOffset(1, 0); err == nil {
		t.Fatal("zero page size was accepted")
	}
}

func TestStatsListHandlersRejectUnrepresentableOffset(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	query := fmt.Sprintf("page=%s&pageSize=100", strconv.Itoa(maxInt))

	tests := []struct {
		name   string
		route  string
		handle gin.HandlerFunc
	}{
		{name: "players", route: "/players", handle: GetPlayerList},
		{name: "sessions", route: "/players/1/sessions", handle: GetPlayerSessions},
	}

	gin.SetMode(gin.TestMode)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			router.GET(tc.route, tc.handle)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.route+"?"+query, nil))
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s, want 400", response.Code, response.Body.String())
			}
		})
	}
}
