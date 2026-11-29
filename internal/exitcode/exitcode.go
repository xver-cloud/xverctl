// Package exitcode holds the exit codes of xverctl. They are part of its contract and never change
// meaning.
package exitcode

const (
	OK           = 0  // success, a dry run that can be carried out included
	General      = 1  // anything else: 5xx, internal_error
	Usage        = 2  // wrong use or invalid input: 400, 422
	NotFound     = 3  // 404
	Unauthorized = 4  // sign-in needed: 401
	Forbidden    = 5  // scope, project access, KYC, e-mail: 403
	Confirm      = 6  // confirmation needed: no terminal and no --yes, or the answer was no
	Credit       = 7  // credit or quota: 402, quota_exceeded and other limits
	Conflict     = 8  // busy or in conflict: 409
	Timeout      = 9  // waiting ran out of time; the operation still runs
	RateLimited  = 10 // 429
)

// Table describes every code, for help --json and the docs.
var Table = []struct {
	Code    int    `json:"code"`
	Meaning string `json:"meaning"`
}{
	{OK, "success, including a dry run that can be carried out"},
	{General, "general error (5xx, internal_error)"},
	{Usage, "wrong use or invalid input (400, 422)"},
	{NotFound, "not found (404)"},
	{Unauthorized, "sign-in needed (401)"},
	{Forbidden, "not allowed: scope, project access, KYC or e-mail (403)"},
	{Confirm, "confirmation needed: no terminal and no --yes, or the answer was no"},
	{Credit, "credit or quota (402, quota_exceeded, limits)"},
	{Conflict, "busy or in conflict (409)"},
	{Timeout, "timed out waiting; the operation is still running"},
	{RateLimited, "too many requests (429)"},
}

// creditCodes are the 422 codes that mean a limit of the account, not invalid input.
var creditCodes = map[string]bool{
	"quota_exceeded":               true,
	"ssh_key_limit":                true,
	"block_volume_limit":           true,
	"block_volume_too_large":       true,
	"block_storage_quota_exceeded": true,
	"insufficient_credit":          true,
	"spend_blocked":                true,
	"reserved_ip_limit":            true,
	"storage_limit":                true,
	"storage_write_blocked":        true,
	"storage_suspended":            true,
}

// FromHTTP maps an answer of the API to an exit code. code is the problem code, if any.
func FromHTTP(status int, code string) int {
	switch {
	case status >= 200 && status < 300:
		return OK
	case status == 401:
		return Unauthorized
	case status == 402:
		return Credit
	case status == 403:
		return Forbidden
	case status == 404:
		return NotFound
	case status == 409:
		return Conflict
	case status == 429:
		return RateLimited
	case status == 422 && creditCodes[code]:
		return Credit
	case status >= 400 && status < 500:
		return Usage
	default:
		return General
	}
}

// FromCode maps a problem code without an HTTP status, such as the error of a failed operation or a
// blocker of a dry run.
func FromCode(code string) int {
	if creditCodes[code] {
		return Credit
	}
	switch code {
	case "unauthenticated", "token_invalid", "token_expired", "token_revoked":
		return Unauthorized
	case "termination_protection_web_only", "account_suspended", "email_not_verified", "kyc_required",
		"owner_ineligible", "insufficient_scope", "project_access_denied", "password_access_denied",
		"token_not_allowed", "beta_not_enabled":
		return Forbidden
	case "resource_not_found", "project_not_found", "operation_not_found", "not_found", "reserved_ip_not_enabled", "storage_not_available":
		return NotFound
	case "install_in_progress", "resource_busy", "rename_cooldown", "termination_protected", "server_not_ready",
		"server_has_no_password", "volume_attached", "project_mismatch", "project_changed", "backup_not_enabled",
		"backup_not_restorable", "backup_in_progress", "resize_not_allowed", "ssh_key_duplicate", "idempotency_in_progress",
		"reserved_ip_attached", "reserved_ip_not_attached", "reserved_ip_primary", "reserved_ip_busy", "storage_not_enabled", "bucket_name_taken", "bucket_not_empty":
		return Conflict
	case "rate_limited":
		return RateLimited
	case "invalid_request", "invalid_cursor", "project_required", "idempotency_key_required", "validation_failed",
		"idempotency_mismatch", "plan_unavailable", "image_unavailable", "image_requirement_not_met", "ssh_key_not_supported",
		"method_not_allowed", "payload_too_large", "server_cannot_attach":
		return Usage
	}
	return General
}
