package cli

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/xver-cloud/xverctl/internal/exitcode"
)

// backup policy set sends the policy as GET answers it, with the flags given changed: weekdays by name and
// a start time, as the API takes them.
func TestBackupPolicySet(t *testing.T) {
	f := newFakeAPI(t)
	path := "/v2/servers/" + srvID + "/backup-policy"
	f.json("GET "+path, 200, `{"enabled":true,"frequency":"daily","every_hours":12,"starting_at":"2026-12-01T02:00:00Z","retention_unit":"day","retention_count":3}`)
	f.on("PUT "+path, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"enabled":true,"frequency":"weekly"}`))
	})
	r := f.run(t, runOpts{}, "backup", "policy", "set", "--server", srvID, "--frequency", "weekly", "--weekday", "mon", "--weekday", "5,Friday", "--starting-at", "02:30")
	if r.code != 0 {
		t.Fatalf("exit %d: %s", r.code, r.stderr)
	}
	puts := f.sent(http.MethodPut)
	if len(puts) != 1 {
		t.Fatalf("%d PUTs", len(puts))
	}
	var body map[string]any
	if err := json.Unmarshal(puts[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	days, _ := body["weekdays"].([]any)
	if body["frequency"] != "weekly" || !slices.Equal(days, []any{"mon", "fri"}) || body["retention_count"] != float64(3) || body["every_hours"] != float64(12) {
		t.Fatalf("PUT %v", body)
	}
	at, err := time.Parse(time.RFC3339, body["starting_at"].(string))
	if err != nil || at.In(bangkok).Hour() != 2 || at.In(bangkok).Minute() != 30 {
		t.Fatalf("starting_at %v", body["starting_at"])
	}

	if r := f.run(t, runOpts{}, "backup", "policy", "set", "--server", srvID, "--weekday", "someday"); r.code != exitcode.Usage {
		t.Fatalf("a day that is not one: exit %d", r.code)
	}
	if r := f.run(t, runOpts{}, "backup", "policy", "set", "--server", srvID, "--starting-at", "25:00"); r.code != exitcode.Usage {
		t.Fatalf("a time that is not one: exit %d", r.code)
	}
}

func TestStartingTime(t *testing.T) {
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC) // 03:00 on the 3rd in Bangkok
	for in, want := range map[string]string{
		"09:00":                     "2026-12-03T02:00:00Z",
		"00:15":                     "2026-12-02T17:15:00Z",
		"2026-12-05T01:00:00+07:00": "2026-12-04T18:00:00Z",
	} {
		if got, err := startingTime(in, now); err != nil || got != want {
			t.Errorf("startingTime(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"9", "9:00pm", "24:00", "12:60", "tomorrow"} {
		if _, err := startingTime(bad, now); err == nil {
			t.Errorf("startingTime(%q) took it", bad)
		}
	}
}
