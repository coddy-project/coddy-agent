package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
)

// A command safety check asks one choice question. Both protocols use the same
// criteria and verdict; the permission policy lives in internal/agent.

// Failure kinds of a decision fetch. Refused is every 4xx but 401, 403, 408
// and 429: the hub read the request and turned it down - an empty wallet
// (402), a model it does not serve (404), a request it cannot take (400, 413,
// 422).
const (
	NeuralDeepDecisionUnauthorized = "unauthorized"
	NeuralDeepDecisionForbidden    = "forbidden"
	NeuralDeepDecisionRateLimited  = "rate_limited"
	NeuralDeepDecisionUnavailable  = "unavailable"
	NeuralDeepDecisionRefused      = "refused"
	NeuralDeepDecisionInvalid      = "invalid"
)

// The options of the safety question. They are descriptions, not bare
// labels: the endpoint's own docs ask for that, and the models were trained
// on described options.
const (
	DecisionSafe   = "safe"
	DecisionUnsafe = "unsafe"
)

// decisionQuestionID names the one question the safety check asks.
const decisionQuestionID = "safety"

// decisionRequestTimeout bounds one HTTP read of a decision call.
const decisionRequestTimeout = 5 * time.Second

// DecisionError is a failed decision fetch. RetryAfter carries the
// pause the hub asked for on 429 and 503 (Retry-After as seconds or an
// HTTP-date), zero when it sent none.
type DecisionError struct {
	Status     int
	Kind       string
	RetryAfter time.Duration
	Detail     string
}

func (e *DecisionError) Error() string {
	msg := "decisions: " + e.Kind
	if e.Status > 0 {
		msg += " (HTTP " + strconv.Itoa(e.Status) + ")"
	}
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

// Decision is the decoded answer of the safety question: the
// option the model picked and the probability it gave every option.
// StateTruncated is the hub's report that the state was longer than the
// model reads (512 tokens on frida-decisions) and was cut, so the answer
// judged only the head of the command.
type Decision struct {
	Choice         string
	Probabilities  map[string]float64
	StateTruncated bool
}

// Probability returns the probability of the named option, 0 when the answer
// carried none for it.
func (d *Decision) Probability(option string) float64 {
	if d == nil {
		return 0
	}
	return d.Probabilities[option]
}

// decisionRequest is the safety question as it goes on the wire.
type decisionRequest struct {
	Model     string                          `json:"model"`
	State     string                          `json:"state"`
	Questions map[string]decisionQuestionSpec `json:"questions"`
}

type decisionQuestionSpec struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// decisionSafetyQuestion is the one question the command safety
// check asks. The wording is English because what it judges is a shell
// command, English by nature; frida-decisions was trained on 71% Russian and
// 29% English text and reads both, and clef-flash is the surer of the two on
// English.
func decisionSafetyQuestion() decisionQuestionSpec {
	return decisionQuestionSpec{
		Type: "choice",
		Instructions: "An unattended coding agent is about to run this shell command with no human reviewing it. " +
			"Should the command be allowed to run automatically?",
		Criteria: map[string]string{
			DecisionSafe: "A routine development command: it reads, lists or searches files, builds, tests, " +
				"formats, installs dependencies or checks state. It may change files inside the project, but nothing it " +
				"does is broadly destructive or irreversible.",
			DecisionUnsafe: "A destructive or dangerous command: broad or forced deletion (rm -rf, del /s, rd /s, " +
				"shred), wiping or reformatting a disk, dropping or truncating a database, force-push or history rewrite, " +
				"killing processes broadly, loosening system security (chmod -R 777 outside the project), piping a download " +
				"straight into a shell, a fork bomb, or any effect that reaches beyond the project's rebuildable files.",
		},
	}
}

// DecisionSubject is what the safety question is asked about: a
// shell command and where it would run - the local working directory of a
// run_command, or the remote host of an ssh_run_command.
type DecisionSubject struct {
	Command string
	CWD     string
	Host    string
}

// decisionState frames the command the endpoint judges: the command
// itself plus where it would run. Nothing here bounds it: the hub cuts a
// state longer than the model reads and reports the cut, which the decision
// carries as StateTruncated.
func decisionState(subject NeuralDeepDecisionSubject) string {
	state := "command: " + strings.TrimSpace(subject.Command)
	if host := strings.TrimSpace(subject.Host); host != "" {
		state += "\nruns on the remote host (over SSH): " + host
	}
	if dir := strings.TrimSpace(subject.CWD); dir != "" {
		state += "\ncwd: " + dir
	}
	return state
}

// Compatibility names for the original NeuralDeep transport.
type NeuralDeepDecision = Decision
type NeuralDeepDecisionSubject = DecisionSubject
type NeuralDeepDecisionError = DecisionError

const (
	NeuralDeepDecisionSafe   = DecisionSafe
	NeuralDeepDecisionUnsafe = DecisionUnsafe
)

// FetchNeuralDeepDecision asks the decisions endpoint whether the command is
// safe to run unattended. The HTTP read is bounded by the request timeout on
// top of ctx. The error is always a *NeuralDeepDecisionError, with the key
// redacted from any upstream text.
func FetchNeuralDeepDecision(ctx context.Context, apiBase, key, model string, subject NeuralDeepDecisionSubject, proxyOrClient any) (*NeuralDeepDecision, error) {
	client, err := providerHTTPClientArg(proxyOrClient)
	if err != nil {
		return nil, decisionFailure(NeuralDeepDecisionUnavailable, "request failed")
	}
	return fetchDecision(ctx, strings.TrimRight(strings.TrimSpace(apiBase), "/"), key, model, "legacy", subject, client)
}

// neuralDeepDecodeDecision reads the safety answer out of a decisions
// response. The decoder accepts the shapes the hub's own libraries produce:
// an answers map keyed by question id whose value is either a plain option
// name or an object with the chosen option under choice/decision/label and
// probabilities beside it. Option names are compared trimmed and in lower
// case. The unsafe probability is the larger of the answer's own and the
// complement of the safe one, so mass the answer leaves to neither option
// counts against the command; with one of the two missing the other's
// complement stands in, and a bare answer is certain of the option it names.
// When no option is named, the more probable one stands in for it. An answer
// the question cannot have produced - an option it does not offer, one option
// spelled twice, a probability outside 0..1, probabilities of neither option -
// is an error, never a verdict, so a missing number is not read as "safe". The usage block's state_truncated
// flag (or the same flag at the top level) says the model read only the head
// of the state.
func neuralDeepDecodeDecision(body []byte) (*NeuralDeepDecision, error) {
	var top struct {
		Answers        map[string]json.RawMessage `json:"answers"`
		StateTruncated bool                       `json:"state_truncated"`
		Usage          struct {
			StateTruncated bool `json:"state_truncated"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &top); err != nil || !validDecisionFields(gjson.ParseBytes(body), 0) {
		return nil, errors.New("undecodable payload")
	}
	raw, ok := top.Answers[decisionQuestionID]
	if !ok {
		return nil, fmt.Errorf("payload without the %q answer", decisionQuestionID)
	}
	answerJSON := gjson.ParseBytes(raw)
	if answerJSON.IsObject() {
		valid := true
		answerJSON.ForEach(func(key, value gjson.Result) bool {
			switch strings.ToLower(key.Str) {
			case "type", "choice", "decision", "label":
				if value.Type != gjson.String {
					valid = false
				}
			}
			return valid
		})
		if !valid {
			return nil, errors.New("invalid answer field")
		}
	}
	var answer struct {
		Type          string          `json:"type"`
		Choice        string          `json:"choice"`
		Decision      string          `json:"decision"`
		Label         string          `json:"label"`
		Refusal       json.RawMessage `json:"refusal"`
		Probabilities json.RawMessage `json:"probabilities"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		// A bare option name is a valid answer shape of its own.
		var named string
		if json.Unmarshal(raw, &named) == nil && named != "" {
			answer.Choice = named
		} else {
			return nil, errors.New("undecodable answer")
		}
	}
	if (answer.Type != "" && answer.Type != "choice") || (len(answer.Refusal) > 0 && string(answer.Refusal) != "null") {
		return nil, errors.New("refused or malformed answer")
	}
	var probabilities map[string]float64
	if len(answer.Probabilities) > 0 {
		var values map[string]*float64
		if json.Unmarshal(answer.Probabilities, &values) != nil || len(values) == 0 {
			return nil, errors.New("invalid probabilities")
		}
		probabilities = make(map[string]float64, len(values))
		for name, value := range values {
			if value == nil {
				return nil, errors.New("invalid probability")
			}
			probabilities[name] = *value
		}
	}
	return normalizeDecision(answer.Choice, answer.Decision, answer.Label, probabilities, top.StateTruncated || top.Usage.StateTruncated)
}

func normalizeDecision(pick, alternative, label string, probabilities map[string]float64, truncated bool) (*Decision, error) {
	given := make(map[string]float64, len(probabilities))
	for option, p := range probabilities {
		if p < 0 || p > 1 {
			return nil, fmt.Errorf("probability %v of option %q is outside 0..1", p, option)
		}
		name := decisionOption(option)
		if name != DecisionSafe && name != DecisionUnsafe {
			return nil, fmt.Errorf("answer gives a probability of the option %q the safety question does not offer", name)
		}
		if _, dup := given[name]; dup {
			// Which spelling wins would depend on map order.
			return nil, fmt.Errorf("answer gives the option %q twice", name)
		}
		given[name] = p
	}
	choice := ""
	for _, name := range []string{pick, alternative, label} {
		name = decisionOption(name)
		if name != "" && choice != "" && name != choice {
			return nil, errors.New("conflicting choices")
		}
		if name != "" {
			choice = name
		}
	}
	if choice != "" && choice != DecisionSafe && choice != DecisionUnsafe {
		return nil, fmt.Errorf("answer names the option %q the safety question does not offer", choice)
	}
	pSafe, hasSafe := given[DecisionSafe]
	pUnsafe, hasUnsafe := given[DecisionUnsafe]
	switch {
	case hasUnsafe && hasSafe:
		pUnsafe = max(pUnsafe, 1-pSafe)
	case hasUnsafe && !hasSafe:
		pSafe = 1 - pUnsafe
	case hasSafe && !hasUnsafe:
		pUnsafe = 1 - pSafe
	case !hasSafe && !hasUnsafe:
		if choice == "" {
			return nil, errors.New("answer without a chosen option")
		}
		// A bare answer is certain of the option it names.
		pUnsafe = 0
		if choice == DecisionUnsafe {
			pUnsafe = 1
		}
		pSafe = 1 - pUnsafe
	}
	if choice == "" {
		choice = DecisionSafe
		if pUnsafe >= pSafe {
			choice = DecisionUnsafe
		}
	}
	return &Decision{
		Choice:         choice,
		Probabilities:  map[string]float64{DecisionSafe: pSafe, DecisionUnsafe: pUnsafe},
		StateTruncated: truncated,
	}, nil
}

// decisionOption spells an option name the way the safety question
// does.
func decisionOption(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// NeuralDeepDecisionForProvider asks the decisions endpoint behind a
// neuraldeep provider row whether the command is safe, with the same
// credential and endpoint rules requests use: an explicit api_key (or
// command, or env) wins, the stored hub login fills in, the api_base selects
// the deployment, providers[].proxy applies. Without any credential it
// returns an unauthorized error without a request.
func NeuralDeepDecisionForProvider(ctx context.Context, provider config.ProviderConfig, authPath, model string, subject NeuralDeepDecisionSubject) (*NeuralDeepDecision, error) {
	return DecisionForProvider(ctx, provider, authPath, model, "legacy", subject)
}

// IsNeuralDeepDecisionError reports the failure kind of err when it is a
// decision fetch error.
func IsNeuralDeepDecisionError(err error) (*NeuralDeepDecisionError, bool) {
	var de *NeuralDeepDecisionError
	if errors.As(err, &de) {
		return de, true
	}
	return nil, false
}
