package websocket

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/angvp/tango/realtime"
)

func TestAHEADOnAWebSocketRouteIsRefusedAsAPlainGETIs(t *testing.T) {
	base, _ := newFramingServer(t, func(string) realtime.Logic { return framedE2ELogic{} })
	client := &http.Client{Timeout: 5 * time.Second}
	statuses := map[string]int{}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		request, err := http.NewRequest(method, "http"+strings.TrimPrefix(base, "ws")+"/rooms/a/ws?user=u", nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		statuses[method] = response.StatusCode
	}
	if statuses[http.MethodGet] != http.StatusUpgradeRequired || statuses[http.MethodHead] != http.StatusUpgradeRequired {
		t.Fatalf("statuses = %v, want 426 for both", statuses)
	}
}
