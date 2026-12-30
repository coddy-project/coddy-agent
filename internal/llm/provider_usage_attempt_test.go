package llm

import "testing"

func TestUsageCredentialMatching(t *testing.T) {
	rejected := ProviderUsageRefresh{tokenHash: UsageCredentialFingerprint("old")}
	if !rejected.matches("old") || rejected.matches("new") {
		t.Fatal("rejection did not match the process-keyed credential fingerprint")
	}
	login := opencodeAuthFile{RefreshToken: "old", LoginID: "existing-login"}
	login.RefreshToken = "rotated"
	if login.loginID() != "existing-login" {
		t.Fatal("rotation changed a persisted login ID")
	}
}
