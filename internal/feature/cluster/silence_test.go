package featurecluster

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/svrforum/SFPanel/internal/api/response"
	"github.com/svrforum/SFPanel/internal/cluster"
)

func TestDismissOffline_OnlyWhatIsOff(t *testing.T) {
	h := &Handler{Manager: tokenLeader(t)}
	v, _ := json.Marshal(cluster.Node{ID: "far", Name: "far-server", Kind: cluster.KindAgent})
	if err := h.Manager.GetRaft().Apply(cluster.Command{Type: cluster.CmdAddNode, Value: v}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id     string
		status int
		code   string
	}{
		{"far", http.StatusConflict, response.ErrAttentionItemGone}, // this leader has only begun to listen
		{h.Manager.LocalNodeID(), http.StatusConflict, response.ErrAttentionItemGone},
		{"nobody", http.StatusNotFound, response.ErrNotFound},
	} {
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/", nil), rec)
		c.SetParamNames("id")
		c.SetParamValues(tc.id)
		if err := h.DismissOffline(c); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != tc.status || body.Error.Code != tc.code {
			t.Errorf("%s: %d %s, want %d %s", tc.id, rec.Code, rec.Body, tc.status, tc.code)
		}
	}
	// The lists still answer with whole nodes.
	nodes, _ := getOverview(t, h)["nodes"].([]interface{})
	if len(nodes) != 2 {
		t.Fatalf("the overview lists %v", nodes)
	}
	for _, n := range nodes {
		n := n.(map[string]interface{})
		if n["id"] == "" || n["name"] == "" || n["status"] == nil {
			t.Errorf("a node is listed as %v", n)
		}
		if _, off := n["silent_since"]; off {
			t.Errorf("%v is called off by a leader that has only begun to listen", n["id"])
		}
	}
}
