package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// shortcut: a refresh can still race the grok CLI, which does not take this lock. Upgrade when grok grows a shared refresh lock.

type grokRefreshFunc func(ctx context.Context, issuer, clientID, refreshToken string) (access, next string, exp time.Time, err error)

type grokStore struct {
	Path    string
	Now     func() time.Time
	Refresh grokRefreshFunc
}

func (s *grokStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *grokStore) access(ctx context.Context) (string, error) {
	unlock, err := lockAuth(s.Path + ".refresh.lock")
	if err != nil {
		return "", err
	}
	defer unlock()

	acc, top, accountKey, err := readGrokAccount(s.Path)
	if err != nil {
		return "", err
	}
	exp, err := parseGrokExpiry(acc.ExpiresAt)
	if err != nil {
		return "", err
	}
	if s.now().Before(exp.Add(-grokRefreshSkew)) {
		return acc.Key, nil
	}
	if s.Refresh == nil {
		return "", errors.New("grok: access token expired and refresh is not configured")
	}
	if acc.Issuer == "" || acc.ClientID == "" || acc.RefreshToken == "" {
		return "", errors.New("grok: auth file has no oidc issuer, client id, or refresh token")
	}
	used := acc.RefreshToken
	access, next, newExp, err := s.Refresh(ctx, acc.Issuer, acc.ClientID, used)
	if err != nil {
		return "", err
	}
	if access == "" || next == "" || newExp.IsZero() {
		return "", errors.New("grok: refresh returned an incomplete token")
	}
	again, _, _, err := readGrokAccount(s.Path)
	if err != nil {
		return "", err
	}
	if again.RefreshToken != used {
		return again.Key, nil
	}
	acc.Key = access
	acc.RefreshToken = next
	acc.ExpiresAt = newExp.UTC().Format(time.RFC3339Nano)
	if err := writeGrokAccount(s.Path, top, accountKey, acc); err != nil {
		return "", err
	}
	return access, nil
}

func grokAccess(ctx context.Context, path string, hc *http.Client) (string, error) {
	if path == "" {
		return "", errors.New("grok: auth file path is empty")
	}
	s := &grokStore{
		Path: path,
		Refresh: func(ctx context.Context, issuer, clientID, refreshToken string) (string, string, time.Time, error) {
			return grokOAuthRefresh(ctx, hc, issuer, clientID, refreshToken)
		},
	}
	return s.access(ctx)
}

type grokAccount struct {
	Key          string
	RefreshToken string
	ExpiresAt    string
	Issuer       string
	ClientID     string
	fields       map[string]any
}

func readGrokAccount(path string) (grokAccount, map[string]json.RawMessage, string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return grokAccount{}, nil, "", err
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return grokAccount{}, nil, "", err
	}
	names := make([]string, 0, len(top))
	for name := range top {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		var fields map[string]any
		if err := json.Unmarshal(top[name], &fields); err != nil {
			continue
		}
		key, _ := fields["key"].(string)
		refresh, _ := fields["refresh_token"].(string)
		if key == "" || refresh == "" {
			continue
		}
		return grokAccount{
			Key:          key,
			RefreshToken: refresh,
			ExpiresAt:    jsonString(fields["expires_at"]),
			Issuer:       jsonString(fields["oidc_issuer"]),
			ClientID:     jsonString(fields["oidc_client_id"]),
			fields:       fields,
		}, top, name, nil
	}
	return grokAccount{}, nil, "", errors.New("grok: auth file has no refreshable account")
}

func jsonString(v any) string {
	s, _ := v.(string)
	return s
}

func writeGrokAccount(path string, top map[string]json.RawMessage, accountKey string, acc grokAccount) error {
	if acc.fields == nil {
		return errors.New("grok: auth account has no fields")
	}
	acc.fields["key"] = acc.Key
	acc.fields["refresh_token"] = acc.RefreshToken
	acc.fields["expires_at"] = acc.ExpiresAt
	body, err := json.Marshal(acc.fields)
	if err != nil {
		return err
	}
	top[accountKey] = body
	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "auth-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(out); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

func parseGrokExpiry(v string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	return time.Time{}, errors.New("grok: unparsed expires_at")
}

func grokOAuthRefresh(ctx context.Context, hc *http.Client, issuer, clientID, refreshToken string) (string, string, time.Time, error) {
	if strings.TrimSpace(issuer) == "" || strings.TrimSpace(clientID) == "" || refreshToken == "" {
		return "", "", time.Time{}, errors.New("grok: refresh is missing issuer, client id, or refresh token")
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second, CheckRedirect: refuseRedirect}
	}
	endpoint := strings.TrimRight(issuer, "/") + "/oauth2/token"
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", time.Time{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return "", "", time.Time{}, fmt.Errorf("grok: refresh rejected: %d", resp.StatusCode)
	}
	var parsed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", "", time.Time{}, err
	}
	if parsed.ExpiresIn <= 0 {
		return "", "", time.Time{}, errors.New("grok: refresh omitted expires_in")
	}
	return parsed.AccessToken, parsed.RefreshToken, time.Now().Add(time.Duration(parsed.ExpiresIn) * time.Second), nil
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}
