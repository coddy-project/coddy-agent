//go:build http

package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

const cursorSpendURL = "https://api.cursor.com/teams/spend"

// Cursor's Team Admin API reports spending and configured caps, not CLI quota.
// Keep omitted values distinct from zero and do not infer enforcement or resets.
type cursorMemberSpend struct {
	SpendCents               *float64 `json:"spendCents,omitempty"`
	OverallSpendCents        *float64 `json:"overallSpendCents,omitempty"`
	IncludedSpendCents       *float64 `json:"includedSpendCents,omitempty"`
	MonthlyLimitDollars      *float64 `json:"monthlyLimitDollars,omitempty"`
	HardLimitOverrideDollars *float64 `json:"hardLimitOverrideDollars,omitempty"`
}

func cursorTeamSpend(ctx context.Context, hc *http.Client, key, email string) (*cursorMemberSpend, error) {
	// https://cursor.com/docs/account/teams/admin-api (Get Spending Data).
	body, err := json.Marshal(map[string]any{"searchTerm": email, "page": 1, "pageSize": 25})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cursorSpendURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(key, "")
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := hc.Do(req)
	if err != nil {
		return nil, errors.New("request to Cursor Team Admin API failed")
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New("key was refused by Cursor Team Admin API")
	default:
		return nil, errors.New("request to Cursor Team Admin API failed")
	}
	var result struct {
		Members *[]struct {
			Email string `json:"email"`
			cursorMemberSpend
		} `json:"teamMemberSpend"`
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &result) != nil || result.Members == nil {
		return nil, errors.New("unrecognized spending response from Cursor Team Admin API")
	}
	for _, member := range *result.Members {
		if strings.EqualFold(strings.TrimSpace(member.Email), email) {
			return &member.cursorMemberSpend, nil
		}
	}
	return nil, nil
}

func (s *Server) cursorTeamUsagePost(w http.ResponseWriter, r *http.Request) {
	if !requireJSONRequest(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	c := s.activeCfg()
	if c == nil {
		writeCoddyConfigErr(w, 500, "config unavailable")
		return
	}
	var body struct {
		Email string  `json:"email"`
		Proxy *string `json:"proxy"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		writeCoddyConfigErr(w, 400, "invalid JSON body")
		return
	}
	p := c.FindProvider(strings.TrimSpace(r.PathValue("name")))
	if p == nil || p.Type != config.CursorProviderType || !p.EffectiveUsageLimitsPanel() {
		writeCodexAuthJSON(w, 200, map[string]any{"ok": false, "unsupported": true})
		return
	}
	// Escape '-' to '_' in the same style as provider keys, but refuse
	// ambiguous names so a similarly named row cannot borrow this key.
	env := cursorAdminKeyName(p.Name)
	for _, other := range c.Providers {
		if other.Name != p.Name && other.Type == config.CursorProviderType && cursorAdminKeyName(other.Name) == env {
			writeCoddyConfigErr(w, 409, "Cursor provider names map to the same Admin key variable")
			return
		}
	}
	key := strings.TrimSpace(os.Getenv(env))
	if key == "" {
		writeCodexAuthJSON(w, 200, map[string]any{"ok": false, "unsupported": true})
		return
	}
	if body.Proxy != nil && !sameCursorUsageProxy(*body.Proxy, p.Proxy) {
		writeCoddyConfigErr(w, 409, "save the Cursor provider proxy before checking team spending")
		return
	}
	email := strings.TrimSpace(body.Email)
	if len(email) > 254 || !strings.Contains(email, "@") || strings.ContainsAny(email, "\r\n\t ") {
		writeCoddyConfigErr(w, 400, "Cursor account email is required")
		return
	}
	hc, err := s.cursorUsageClient(p.Proxy)
	if err != nil {
		writeCoddyConfigErr(w, 400, "invalid Cursor provider proxy")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), cursorCommandTimeout)
	defer cancel()
	connected, currentEmail, err := cursorAccount(ctx, *p)
	if err != nil {
		writeCoddyConfigErr(w, 502, err.Error())
		return
	}
	if !connected || !strings.EqualFold(currentEmail, email) {
		writeCoddyConfigErr(w, 409, "Cursor CLI account changed or email unavailable; refresh account status")
		return
	}
	spend, err := cursorTeamSpend(ctx, hc, key, currentEmail)
	if err != nil {
		writeCoddyConfigErr(w, 502, err.Error())
		return
	}
	writeCodexAuthJSON(w, 200, map[string]any{"ok": true, "spending": spend})
}

func cursorAdminKeyName(row string) string {
	return strings.TrimSuffix(config.ProviderAPIKeyEnvVarName(row), "_API_KEY") + "_CURSOR_ADMIN_API_KEY"
}

func sameCursorUsageProxy(a, b string) bool {
	am, au, ae := config.ParseProxySetting(a)
	bm, bu, be := config.ParseProxySetting(b)
	return ae == nil && be == nil && am == bm && (au == nil || au.String() == bu.String())
}
