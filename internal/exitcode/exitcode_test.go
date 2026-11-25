package exitcode

import "testing"

func TestFromHTTP(t *testing.T) {
	cases := []struct {
		status int
		code   string
		want   int
	}{
		{200, "", OK}, {202, "", OK}, {204, "", OK},
		{400, "invalid_request", Usage}, {400, "project_required", Usage},
		{401, "token_expired", Unauthorized},
		{402, "insufficient_credit", Credit},
		{403, "insufficient_scope", Forbidden}, {403, "termination_protection_web_only", Forbidden},
		{404, "resource_not_found", NotFound},
		{405, "method_not_allowed", Usage}, {413, "payload_too_large", Usage},
		{409, "termination_protected", Conflict}, {409, "resource_busy", Conflict},
		{422, "validation_failed", Usage}, {422, "quota_exceeded", Credit}, {422, "ssh_key_limit", Credit},
		{422, "block_storage_quota_exceeded", Credit}, {422, "plan_unavailable", Usage},
		{429, "rate_limited", RateLimited},
		{500, "internal_error", General}, {502, "outcome_unknown", General}, {503, "capacity_unavailable", General},
	}
	for _, c := range cases {
		if got := FromHTTP(c.status, c.code); got != c.want {
			t.Errorf("FromHTTP(%d, %s) = %d, want %d", c.status, c.code, got, c.want)
		}
	}
}

func TestFromCode(t *testing.T) {
	for code, want := range map[string]int{
		"quota_exceeded": Credit, "insufficient_scope": Forbidden, "termination_protected": Conflict,
		"resource_not_found": NotFound, "token_revoked": Unauthorized, "rate_limited": RateLimited,
		"validation_failed": Usage, "upstream_failed": General, "something_new": General,
	} {
		if got := FromCode(code); got != want {
			t.Errorf("FromCode(%s) = %d, want %d", code, got, want)
		}
	}
}

func TestTableIsComplete(t *testing.T) {
	seen := map[int]bool{}
	for _, e := range Table {
		seen[e.Code] = true
	}
	for c := OK; c <= RateLimited; c++ {
		if !seen[c] {
			t.Errorf("exit code %d is not described", c)
		}
	}
}
