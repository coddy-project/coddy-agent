// Command modelsgen refreshes internal/llm/models/models.json from
// models.dev: the id, window, max_tokens and image support of every model of
// the providers Coddy has (OpenAI, Anthropic, OpenCode), plus their list prices. It
// writes the catalogs only when their values change and reports changed model limits.
// The separate models.dev v2 snapshot tracks decision capabilities, not URLs.
//
//	go run ./cmd/modelsgen          # refresh (make models-catalog)
//	go run ./cmd/modelsgen -check   # exit 1 when a copy is behind (make models-catalog-check)
//	go run ./cmd/modelsgen -decisions-only # leave the v1 catalogs alone
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/decisioncatalog"
	"github.com/EvilFreelancer/coddy-agent/internal/llm/models"
)

// maxCatalogBytes bounds the download: api.json is about 6 MB.
const maxCatalogBytes = 64 << 20

func main() {
	check := flag.Bool("check", false, "only report which catalogs are behind; exit 1 when any is")
	source := flag.String("source", models.SourceURL, "the catalog: an https address or a local api.json")
	out := flag.String("out", models.Path, "models.json to compare with and write")
	decisionSource := flag.String("decisions-source", decisioncatalog.SourceURL, "the v2 catalog: an https address or a local api.json")
	decisionOut := flag.String("decisions-out", decisioncatalog.Path, "decision catalog to compare with and write")
	decisionOnly := flag.Bool("decisions-only", false, "refresh or check the v2 decision catalog only")
	flag.Parse()

	// Existing v1 fixture callers do not need a network request or a v2 fixture.
	v1Override, v2Override := false, false
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "source", "out":
			v1Override = true
		case "decisions-source", "decisions-out":
			v2Override = true
		}
	})
	stale := false
	if !*decisionOnly {
		stale = refreshV1(*source, *out, *check)
	}
	if *decisionOnly || !v1Override || v2Override {
		changed, err := refreshDecisions(*decisionSource, *decisionOut, *check)
		if err != nil {
			fail(err)
		}
		stale = stale || changed
	}
	if *check && stale {
		os.Exit(1)
	}
}

func refreshV1(source, out string, check bool) bool {
	api, err := read(source)
	if err != nil {
		fail(err)
	}
	priceBytes, err := models.CompactPrices(api)
	if err != nil {
		fail(err)
	}
	fresh, err := models.Compact(api)
	if err != nil {
		fail(err)
	}
	pricePath := filepath.Join(filepath.Dir(out), "prices.json")
	oldPrices, err := os.ReadFile(pricePath)
	if err != nil && !os.IsNotExist(err) {
		fail(err)
	}
	pricesChanged := !bytes.Equal(oldPrices, priceBytes)
	if pricesChanged {
		if check {
			fmt.Fprintln(os.Stderr, "modelsgen: prices.json is behind; run make models-catalog")
		} else if err := os.WriteFile(pricePath, priceBytes, 0o644); err != nil {
			fail(err)
		} else {
			fmt.Printf("modelsgen: wrote %s\n", pricePath)
		}
	}
	current, err := os.ReadFile(out)
	if err != nil && !os.IsNotExist(err) {
		fail(err)
	}
	if bytes.Equal(current, fresh) {
		fmt.Printf("modelsgen: %s is up to date\n", out)
		return pricesChanged
	}
	changes, err := models.Changes(current, fresh)
	if err != nil {
		// A file a merge left conflict markers in is what a refresh repairs.
		changes = fmt.Sprintf("%v; a refresh writes it anew\n", err)
	}
	fmt.Print("modelsgen: ", changes)
	if check {
		fmt.Fprintln(os.Stderr, "modelsgen: run make models-catalog")
		return true
	}
	if err := os.WriteFile(out, fresh, 0o644); err != nil {
		fail(err)
	}
	fmt.Printf("modelsgen: wrote %s\n", out)
	return true
}

func read(source string) ([]byte, error) {
	if !strings.HasPrefix(source, "https://") {
		return os.ReadFile(source)
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(source)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", source, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCatalogBytes+1))
	if err == nil && len(body) > maxCatalogBytes {
		return nil, fmt.Errorf("%s: larger than %d MiB", source, maxCatalogBytes>>20)
	}
	return body, err
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "modelsgen:", err)
	os.Exit(2)
}
