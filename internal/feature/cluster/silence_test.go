package featurecluster

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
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

// The page asks a second time when removing a manager would cost the quorum. It
// got an INVALID_REQUEST whose sentence spoke of a URL parameter, and no way to
// go on.
func TestRemovingAManagerTheQuorumNeedsIsARefusalOfItsOwn(t *testing.T) {
	h := &Handler{Manager: tokenLeader(t)}
	v, _ := json.Marshal(cluster.Node{ID: "m2", Name: "beta-node", Kind: cluster.KindManager, Role: cluster.RoleVoter})
	if err := h.Manager.GetRaft().Apply(cluster.Command{Type: cluster.CmdAddNode, Value: v}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	orig := quorumOnRemove
	t.Cleanup(func() { quorumOnRemove = orig })
	quorumOnRemove = func(*cluster.Manager, string) (string, bool) { return "one voter of two would be left", true }

	remove := func(query string) (int, string) {
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(httptest.NewRequest(http.MethodDelete, "/"+query, nil), rec)
		c.SetParamNames("id")
		c.SetParamValues("m2")
		if err := h.RemoveNode(c); err != nil {
			t.Fatal(err)
		}
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body.Error.Code
	}
	if status, code := remove(""); status != http.StatusConflict || code != response.ErrClusterQuorum {
		t.Errorf("%d %s, want 409 %s", status, code, response.ErrClusterQuorum)
	}
	if h.Manager.GetNode("m2") == nil {
		t.Fatal("it was removed all the same")
	}
	if _, code := remove("?force=true"); code == response.ErrClusterQuorum {
		t.Error("asked a second time, it is refused again")
	}
}

// A manager that does not lead has no events of the cluster but those of when
// it did. With no leader to ask they are what there is.
func TestEventsWithoutALeaderAreThisManagersOwn(t *testing.T) {
	m := tokenLeader(t)
	m.GetEvents().Emit(cluster.EventNodeJoined, "a1", "agent-1", "")
	h := &Handler{Manager: m}
	read := func() string {
		rec := httptest.NewRecorder()
		if err := h.GetEvents(echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/?limit=20", nil), rec)); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %v", rec.Code, err)
		}
		return rec.Body.String()
	}
	if !strings.Contains(read(), `"node_name":"agent-1"`) {
		t.Errorf("the leader answers %s", read())
	}
}
