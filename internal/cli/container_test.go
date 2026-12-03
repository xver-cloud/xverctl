package cli

import (
	"encoding/json"
	"testing"
)

const ctrID = "01JABCDEFGHJKMNPQRSTVWXYZ0"

var containerJSON = `{"id":"` + ctrID + `","name":"web","status":"deploying"}`

// min_scale 0 lets an app sleep again: the API takes it on update since API v2 of 2026-12-03, so
// 0 is sent as 0, and leaving the flag out sends nothing.
func TestContainerUpdateMinScale(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want map[string]any
	}{
		{"zero is sent", []string{"--min-scale", "0"}, map[string]any{"min_scale": float64(0)}},
		{"one is sent", []string{"--min-scale", "1"}, map[string]any{"min_scale": float64(1)}},
		{"left out is not sent", []string{"--max-scale", "5"}, map[string]any{"max_scale": float64(5)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAPI(t)
			f.json("PATCH /v2/containers/"+ctrID, 200, containerJSON)
			r := f.run(t, runOpts{}, append([]string{"container", "update", ctrID, "-o", "json"}, tc.args...)...)
			if r.code != 0 {
				t.Fatalf("exit %d %s", r.code, r.stderr)
			}
			var body map[string]any
			json.Unmarshal(f.sent("PATCH")[0].Body, &body)
			if len(body) != len(tc.want) {
				t.Fatalf("body %v, want %v", body, tc.want)
			}
			for k, v := range tc.want {
				if body[k] != v {
					t.Fatalf("body %v, want %v", body, tc.want)
				}
			}
		})
	}
}

func TestMCPContainerUpdateMinScaleZero(t *testing.T) {
	f := newFakeAPI(t)
	f.json("GET /v2/token", 200, tokenWith("containers:manage"))
	f.json("PATCH /v2/containers/"+ctrID, 200, containerJSON)
	cs, _ := startMCP(t, f, mcpOptions{allowWrite: true})
	if text, isErr := callTool(t, cs, "container_update", map[string]any{"app": ctrID, "min_scale": 0}); isErr {
		t.Fatalf("update: %s", text)
	}
	var body map[string]any
	json.Unmarshal(f.sent("PATCH")[0].Body, &body)
	if v, ok := body["min_scale"]; !ok || v != float64(0) || len(body) != 1 {
		t.Fatalf("body %v", body)
	}
	if _, isErr := callTool(t, cs, "container_update", map[string]any{"app": ctrID}); !isErr {
		t.Fatal("nothing to change must be refused")
	}
}
