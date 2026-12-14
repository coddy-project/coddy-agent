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
	"runtime"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	"github.com/EvilFreelancer/coddy-agent/internal/platform"
)

const grokIssuer = "https://auth.x.ai"

type grokStore struct {
	Path    string
	Refresh func(ctx context.Context, clientID, refreshToken string) (access, next string, exp time.Time, err error)
}

type grokAccount struct {
	Key          string    `json:"key"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	Issuer       string    `json:"oidc_issuer"`
	ClientID     string    `json:"oidc_client_id"`
	UserID       string    `json:"user_id"`
}

func (a grokAccount) fresh() bool { return time.Now().Add(grokRefreshSkew).Before(a.ExpiresAt) }

// GrokLoginStored checks readiness without running grok or refreshing a token.
func GrokLoginStored(base string) bool {
	if !grokUsesCLIToken(grokBaseURL(base)) {
		return false
	}
	a, _, _, err := readGrokAccount(grokAuthPath())
	return err == nil && (a.fresh() || (a.ClientID != "" && a.RefreshToken != ""))
}

func readGrokAccount(path string) (grokAccount, map[string]json.RawMessage, string, error) {
	var account grokAccount
	var top map[string]json.RawMessage
	info, err := os.Lstat(path)
	if err != nil {
		return account, nil, "", fmt.Errorf("grok: run grok login: %w", err)
	}
	const limit = 1 << 20
	if !info.Mode().IsRegular() || info.Size() > limit || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return account, nil, "", errors.New("grok: expected a private regular auth file of at most 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return account, nil, "", err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return account, nil, "", errors.New("grok: auth file changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return account, nil, "", err
	}
	if len(raw) > limit || json.Unmarshal(raw, &top) != nil {
		return account, nil, "", errors.New("grok: invalid auth file")
	}
	var selected string
	for name, data := range top {
		var a grokAccount
		if json.Unmarshal(data, &a) != nil || a.Key == "" || a.ExpiresAt.IsZero() || strings.TrimSuffix(a.Issuer, "/") != grokIssuer {
			continue
		}
		if selected != "" || name == "" {
			return grokAccount{}, nil, "", errors.New("grok: ambiguous CLI login; select one xAI account or set api_key")
		}
		account, selected = a, name
	}
	if selected == "" {
		return account, nil, "", errors.New("grok: no supported xAI login; run grok login or set api_key")
	}
	return account, top, selected, nil
}

// A fresh login needs no lock or write access to the CLI directory. Re-read
// after acquiring the lock: another Coddy process may already have rotated it.
func (s *grokStore) access(ctx context.Context) (string, error) {
	a, _, name, err := readGrokAccount(s.Path)
	if err != nil {
		return "", err
	}
	if a.fresh() {
		return a.Key, nil
	}
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		unlock, ok, err := platform.TryLockFile(s.Path + ".refresh.lock")
		if err != nil {
			return "", err
		}
		if ok {
			defer unlock()
			break
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	current, _, id, err := readGrokAccount(s.Path)
	if err != nil {
		return "", err
	}
	if id != name || current.UserID != a.UserID {
		return "", errors.New("grok: CLI account changed")
	}
	if current.fresh() {
		return current.Key, nil
	}
	if current.ClientID == "" || current.RefreshToken == "" || s.Refresh == nil {
		return "", errors.New("grok: CLI login expired; run grok login")
	}
	access, next, exp, err := s.Refresh(ctx, current.ClientID, current.RefreshToken)
	if err != nil {
		return "", err
	}
	if access == "" || !exp.After(time.Now()) {
		return "", errors.New("grok: refresh returned an incomplete token")
	}
	if next == "" {
		next = current.RefreshToken
	}
	// Grok CLI does not take Coddy's lock. Preserve edits made during the
	// network call and never apply the response to a different login.
	latest, top, id, err := readGrokAccount(s.Path)
	if err != nil {
		return "", err
	}
	if id != name || latest.UserID != current.UserID || latest.ClientID != current.ClientID {
		return "", errors.New("grok: CLI account changed during refresh")
	}
	if latest != current {
		if latest.fresh() {
			return latest.Key, nil
		}
		return "", errors.New("grok: CLI login changed during refresh")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(top[id], &fields); err != nil {
		return "", err
	}
	for k, v := range map[string]string{"key": access, "refresh_token": next, "expires_at": exp.UTC().Format(time.RFC3339Nano)} {
		fields[k], err = json.Marshal(v)
		if err != nil {
			return "", err
		}
	}
	top[id], err = json.Marshal(fields)
	if err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return "", err
	}
	if err := config.AtomicWriteFile(s.Path, append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return access, nil
}

func grokOAuthRefresh(ctx context.Context, hc *http.Client, clientID, refreshToken string) (string, string, time.Time, error) {
	if strings.TrimSpace(clientID) == "" || refreshToken == "" {
		return "", "", time.Time{}, errors.New("grok: refresh is missing client id or refresh token")
	}
	if hc == nil || hc.Transport == nil {
		return "", "", time.Time{}, errors.New("grok: provider HTTP client is required")
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	form.Set("client_id", clientID)
	req, err := http.NewRequestWithContext(withoutModelRequestDispatch(ctx), http.MethodPost, grokTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", time.Time{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := *hc
	client.CheckRedirect = refuseRedirect
	client.Timeout = 30 * time.Second
	resp, err := client.Do(req)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer func() { _ = resp.Body.Close() }()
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
