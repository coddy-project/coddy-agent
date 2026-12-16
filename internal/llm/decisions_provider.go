package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// DecisionForProvider sends one decision request using the selected protocol.
func DecisionForProvider(ctx context.Context, provider config.ProviderConfig, authPath, model, api string, subject DecisionSubject) (*Decision, error) {
	if api != "systemone" && api != "decisions" && api != "legacy" {
		return nil, decisionFailure(NeuralDeepDecisionInvalid, "unsupported protocol")
	}
	if api == "legacy" && provider.Type != "neuraldeep" {
		return nil, decisionFailure(NeuralDeepDecisionInvalid, "legacy protocol requires neuraldeep")
	}
	ctx, cancel := context.WithTimeout(ctx, decisionRequestTimeout)
	defer cancel()
	key, err := provider.EffectiveAPIKeyContextErr(ctx)
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "credential helper interrupted")
	}
	client, err := HTTPClientForProviderProxy(provider.Proxy)
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "invalid provider proxy")
	}
	base := strings.TrimRight(strings.TrimSpace(provider.APIBase), "/")
	switch strings.ToLower(strings.TrimSpace(provider.Type)) {
	case "neuraldeep":
		base = neuralDeepAPIBase(base)
		key = neuralDeepEffectiveKey(key, authPath)
		if key == "" {
			return nil, decisionFailure(NeuralDeepDecisionUnauthorized, "no credential: sign in with coddy providers login "+provider.Name)
		}
	case "opencode":
		base = opencodeDecisionBase(base, api)
		if key == "" && authPath == "" {
			return nil, decisionFailure(NeuralDeepDecisionUnauthorized, "missing credential")
		}
		client, err = opencodeClient(client, key, opencodeSessionHeader(""), authPath)
		if err != nil {
			return nil, decisionFailure(NeuralDeepDecisionUnavailable, "cannot initialize OpenCode")
		}
	case "openai":
		if base == "" {
			if provider.Name != "openai" {
				return nil, decisionFailure(NeuralDeepDecisionUnavailable, "missing provider base")
			}
			base = OpenAIDefaultAPIBase()
		}
		if strings.EqualFold(base, OpenAIDefaultAPIBase()) && key == "" {
			return nil, decisionFailure(NeuralDeepDecisionUnauthorized, "missing credential")
		}
	default:
		return nil, decisionFailure(NeuralDeepDecisionInvalid, "unsupported provider")
	}
	return fetchDecision(ctx, base, key, model, api, subject, client)
}

func fetchDecision(ctx context.Context, base, key, model, api string, subject DecisionSubject, client *http.Client) (*Decision, error) {
	ctx, cancel := context.WithTimeout(ctx, decisionRequestTimeout)
	defer cancel()
	question := decisionSafetyQuestion()
	state := decisionState(subject)
	var payload any = decisionRequest{
		Model: strings.TrimSpace(model), State: state,
		Questions: map[string]decisionQuestionSpec{decisionQuestionID: question},
	}
	if api == "decisions" {
		type choice struct {
			Value       string `json:"value"`
			Description string `json:"description"`
		}
		payload = map[string]any{
			"model": strings.TrimSpace(model), "input": state,
			"questions": []map[string]any{{
				"type": "choice", "name": decisionQuestionID, "instructions": question.Instructions,
				"choices": []choice{{DecisionSafe, question.Criteria[DecisionSafe]}, {DecisionUnsafe, question.Criteria[DecisionUnsafe]}},
			}},
		}
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "cannot encode request")
	}
	endpoint := "/systemone"
	if api != "systemone" {
		endpoint = "/decisions"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+endpoint, strings.NewReader(string(encoded)))
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "invalid provider endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	copyClient := *client
	copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := copyClient.Do(req)
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(body) > 256<<10 {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "invalid response body")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		kind := NeuralDeepDecisionUnavailable
		switch {
		case resp.StatusCode == 401:
			kind = NeuralDeepDecisionUnauthorized
		case resp.StatusCode == 403:
			kind = NeuralDeepDecisionForbidden
		case resp.StatusCode == 429:
			kind = NeuralDeepDecisionRateLimited
		case resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408:
			kind = NeuralDeepDecisionRefused
		}
		return nil, &NeuralDeepDecisionError{Status: resp.StatusCode, Kind: kind, RetryAfter: parseUsageRetryAfter(resp.Header.Get("Retry-After"))}
	}
	if api == "legacy" {
		d, e := neuralDeepDecodeDecision(body)
		if e != nil {
			return nil, &NeuralDeepDecisionError{Status: resp.StatusCode, Kind: NeuralDeepDecisionInvalid, Detail: "invalid answer"}
		}
		return d, nil
	}
	d, err := decodeStrictDecision(body, api)
	if errors.Is(err, errDecisionRefused) {
		return nil, decisionFailure(NeuralDeepDecisionRefused, "model refused")
	}
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionInvalid, "invalid answer")
	}
	return d, nil
}

func opencodeDecisionBase(configured, api string) string {
	base := opencodeAPIBase(configured)
	if api == "decisions" {
		return opencodeOpenAIBase(base)
	}
	return strings.TrimSuffix(base, "/v1") + "/systemone/v1"
}

func decisionFailure(kind, detail string) error {
	return &NeuralDeepDecisionError{Kind: kind, Detail: detail}
}

var errDecisionRefused = errors.New("decision refused")

// encoding/json keeps the last duplicate field and accepts case aliases.
// A duplicate or a null truncation flag must not reverse the verdict:
// unmarshaling null into bool silently leaves it false.
func validDecisionFields(v gjson.Result, depth int) bool {
	if depth > 16 {
		return false
	}
	if !v.IsObject() && !v.IsArray() {
		return true
	}
	seen := make(map[string]bool)
	valid := true
	v.ForEach(func(k, child gjson.Result) bool {
		if k.Type == gjson.String {
			name := strings.ToLower(k.Str)
			if (depth == 0 && name == "usage" && !child.IsObject()) ||
				(name == "state_truncated" && child.Type != gjson.True && child.Type != gjson.False) {
				valid = false
				return false
			}
			if seen[name] {
				valid = false
				return false
			}
			seen[name] = true
		}
		valid = validDecisionFields(child, depth+1)
		return valid
	})
	return valid
}

func decodeStrictDecision(body []byte, api string) (*Decision, error) {
	var top struct {
		Answers        json.RawMessage `json:"answers"`
		StateTruncated bool            `json:"state_truncated"`
		Usage          struct {
			StateTruncated bool `json:"state_truncated"`
		} `json:"usage"`
	}
	if json.Unmarshal(body, &top) != nil || !validDecisionFields(gjson.ParseBytes(body), 0) {
		return nil, errors.New("invalid payload")
	}
	var raw json.RawMessage
	if api == "decisions" {
		var answers []json.RawMessage
		if json.Unmarshal(top.Answers, &answers) != nil {
			return nil, errors.New("invalid answers")
		}
		for _, a := range answers {
			var h struct {
				Name string `json:"name"`
				Type string `json:"type"`
			}
			if json.Unmarshal(a, &h) != nil {
				return nil, errors.New("invalid answer")
			}
			if h.Name == decisionQuestionID {
				if h.Type == "refusal" {
					return nil, errDecisionRefused
				}
				if raw != nil || h.Type != "choice" {
					return nil, errors.New("invalid answer")
				}
				raw = a
			}
		}
	} else {
		var answers map[string]json.RawMessage
		if json.Unmarshal(top.Answers, &answers) != nil {
			return nil, errors.New("invalid answers")
		}
		raw = answers[decisionQuestionID]
	}
	if raw == nil {
		return nil, errors.New("missing answer")
	}
	var a struct {
		Type          string          `json:"type"`
		Choice        string          `json:"choice"`
		Decision      string          `json:"decision"`
		Label         string          `json:"label"`
		Refusal       json.RawMessage `json:"refusal"`
		Probabilities json.RawMessage `json:"probabilities"`
	}
	if json.Unmarshal(raw, &a) != nil || (a.Type != "" && a.Type != "choice") || (len(a.Refusal) > 0 && string(a.Refusal) != "null" && string(a.Refusal) != "\"\"") {
		return nil, errors.New("refused or malformed")
	}
	probabilities := map[string]float64{}
	if api == "decisions" {
		var entries []struct {
			Value       string   `json:"value"`
			Probability *float64 `json:"probability"`
		}
		if json.Unmarshal(a.Probabilities, &entries) != nil {
			return nil, errors.New("invalid probabilities")
		}
		for _, entry := range entries {
			n := decisionOption(entry.Value)
			if entry.Probability == nil || (n != DecisionSafe && n != DecisionUnsafe) {
				return nil, errors.New("invalid probability")
			}
			if _, exists := probabilities[n]; exists {
				return nil, errors.New("duplicate probability")
			}
			probabilities[n] = *entry.Probability
		}
	} else {
		var values map[string]*float64
		if json.Unmarshal(a.Probabilities, &values) != nil {
			return nil, errors.New("invalid probabilities")
		}
		for k, value := range values {
			if value == nil {
				return nil, errors.New("invalid probability")
			}
			probabilities[k] = *value
		}
	}
	if len(probabilities) != 2 {
		return nil, errors.New("missing probabilities")
	}
	// Allow for rounding in the two published probabilities.
	total := 0.0
	for _, p := range probabilities {
		total += p
	}
	if math.Abs(total-1) > 0.001 {
		return nil, errors.New("invalid probability distribution")
	}
	return normalizeDecision(a.Choice, a.Decision, a.Label, probabilities, top.StateTruncated || top.Usage.StateTruncated)
}
