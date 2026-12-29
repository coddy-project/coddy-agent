# Measuring exact recall across compactions

This opt-in experiment makes real, potentially billable calls through the named model's configured provider. It sends a synthetic transcript, offers no tools, and does not read conversation archives or save messages to the configured session directory. The harness loads a scratch copy of the config and uses the configured provider's usual authentication. It leaves the model's context window alone and clears the model's `max_tokens` override in memory. An omitted output limit is not a promise of unlimited generation: the backend still enforces its protocol and defaults. In particular, the Devin adapter uses the model variant's output limit (or its fallback) and clamps it to the remaining context.

## Build and run

Build once from the repository root. Building and running the offline checks do not require provider credentials. Use the same binary for every segment of a measurement.

```bash
mkdir -p build/quality/real50
# For a Responses cache-proof experiment, add -overlay=/absolute/path/to/overlay.json
# if the separate test overlay is needed to unwrap the observer at the auxiliary guard.
go test -c -tags quality -o build/quality/real50/agent-quality.test ./internal/agent

env -u QUALITY_CONFIG -u QUALITY_MODEL build/quality/real50/agent-quality.test \
  -test.run '^TestCompactionQuality' -test.v
```

Run the following function from the repository root in Bash. Invoke it once per model per job (or in separate independent jobs); do not run two processes against the same checkpoint.

```bash
set -o pipefail
export QUALITY_CONFIG="$HOME/.coddy/config.yaml"  # use a trusted config
run_quality() {
  local model="$1" dir="build/quality/real50/$1"
  mkdir -p "$dir" || return
  QUALITY_MODEL="$model" QUALITY_ROUNDS=50 QUALITY_JOB_MINUTES=55 \
    QUALITY_STATE="$dir/state.json" build/quality/real50/agent-quality.test \
    -test.run '^TestCompactionQualityLive$' -test.v -test.timeout=59m \
    | tee -a "$dir/run.log"
}
```

The configured model IDs for this run are:

```text
local/qwen4-35b-a3b
neuraldeep/qwen3.8-flash-next-ru
devin/swe-2-1
kimi/k3.1-pro
codex/gpt-6-luna
codex/gpt-6.3-astra
```

For example, `run_quality codex/gpt-6-luna` starts the run or resumes it from its last completed round. Repeat the same command after a pause. The job deadline is 55 minutes by default, with up to five minutes per call subject to shorter production or provider deadlines. A paused or killed run can leave partial-round events in the log; on resume that round starts over. A provider rejection is not automatically retried. A failed fold leaves the last completed round available for inspection or a later explicit rerun. Use a new directory for a fresh run or a different binary/configuration, especially for a forced-merge variant.

Extract JSON events with `sed -n 's/^QUALITY //p' "$dir/run.log" > "$dir/results.jsonl"` for the chosen model directory. `complete: true` means the raw baseline finished, even if the configured window triggered zero merges. A Go test skip or a successful exit alone does not mean the experiment completed. On resume, `resumed_after_round` is the authoritative checkpoint boundary.

## Checkpoints and measurements

The checkpoint is atomically replaced after each completed round and again after the final raw quiz. It holds `Version`, `Settings`, `SessionID`, `Round`, `Folds`, `Merges`, `Rejected`, `MergeCalls`, `MergedRows`, `Rows`, `Raw`, `Feedback` and `Complete`. `Rows` is the entire synthetic transcript, including retained and superseded summaries. `Raw` is the original four messages per deployment. Both are saved after round 50 even if the raw quiz has not finished, so an independent merge experiment can start from a copy. `Feedback` is null until initialized, then records `Limit`, `Successes`, `Cooldown`, `PairFailures` and `AwaitingMain`. No provider input, credentials, raw provider errors or projection internals are serialized. The next accepted main response establishes a fresh projection after resume; caching across process restarts depends on the provider.

Each deployment adds five current values and one superseded queue value. `internal/agent/compaction_quality_fixture_test.go` fixes the inputs for all 100 supported rounds, including leading zeros. Each fresh run gets a new session ID; resuming keeps the ID in the checkpoint. A main request primes the prefix before each manual fold. The harness records whether a reusable Responses projection was actually returned and the normal merge threshold and aim in tokens. It does not force any merge.

`after` quizzes cover rounds 1 and 5, every tenth round, the final round and each round with an accepted or rejected merge. `before_merge` probes the same history after removing just the new merge row, leaving the ordinary fold in place. The final `raw` quiz uses the full unsummarized transcript. The three unknown controls stay together in the final batch; no batch contains more than 50 questions. The raw reference needs enough provider context for the complete unsummarized fixture.

- `Correct / Known` counts exact current values after trimming whitespace; `ByRound` groups correct answers by the round that introduced them;
- `Stale` counts superseded values, `UnknownCorrect` and `Invented` distinguish abstentions from claims on the controls, and `Invalid` counts missing, empty or duplicate answers;
- `absent_literals` lists values not found verbatim in the visible messages. A matching literal does not prove that the correct association survived;
- `prefix` compares the summarizer's request before its ephemeral instruction with the last main request at the provider boundary. It is not proof of on-wire cache reuse;
- `input`, `cached`, `output`, `stop` and `ms` report provider usage, stop reason and whole-call latency. Zero cached tokens can also mean the provider omitted the counter.

Compare paired scores within a round. Different models can trigger different numbers of merges. A single run does not estimate a population error rate, measure semantic understanding or show whether an agent obeys a remembered constraint.
