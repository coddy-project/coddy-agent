package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	metadataTimeout = 15 * time.Second
	metadataLimit   = 1 << 20
	signatureLimit  = 16 << 10
)

func (s *Service) fetchLatest(ctx context.Context) (*ghRelease, string, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	url := s.opts.APIBase + "/repos/" + DefaultRepo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", errors.New("could not prepare the release check")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "coddy-agent-update")
	resp, err := s.opts.HTTPClient.Do(req)
	if err != nil {
		return nil, "", publicUpdateError(ctx, "could not reach the release server")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("release server returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, metadataLimit+1))
	if err != nil {
		return nil, "", publicUpdateError(ctx, "could not read release metadata")
	}
	if len(data) > metadataLimit {
		return nil, "", errors.New("release metadata exceeds the size limit")
	}
	var rel ghRelease
	if err := json.Unmarshal(data, &rel); err != nil || rel.Draft || rel.Prerelease || !stableVersion.MatchString(rel.TagName) {
		return nil, "", errors.New("release server did not return a stable release")
	}
	return &rel, strings.TrimPrefix(rel.TagName, "v"), nil
}

func (s *Service) authenticatedChecksums(ctx context.Context, rel *ghRelease) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	list, listErr := pickAsset(rel, checksumAssetName)
	sig, sigErr := pickAsset(rel, signatureAssetName)
	if listErr != nil || sigErr != nil {
		return nil, errors.New("the release is missing its signed checksum list")
	}
	body, err := downloadURLLimited(ctx, s.opts.HTTPClient, list.BrowserDownloadURL, nil, metadataLimit)
	if err != nil {
		return nil, publicUpdateError(ctx, "could not download the release checksum list")
	}
	signature, err := downloadURLLimited(ctx, s.opts.HTTPClient, sig.BrowserDownloadURL, nil, signatureLimit)
	if err != nil {
		return nil, publicUpdateError(ctx, "could not download the release signature")
	}
	if err := VerifyReleaseSignature(rel.TagName, body, signature); err != nil {
		return nil, errors.New("could not authenticate the release checksum list")
	}
	return body, nil
}

// Transport, parser and filesystem errors can contain private paths, server
// responses or temporary download credentials. Only the safe message crosses
// the service boundary, except for cancellation and timeouts.
func publicUpdateError(ctx context.Context, message string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errors.New(message)
}
