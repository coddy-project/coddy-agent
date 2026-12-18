package agent

import (
	"fmt"
	"log/slog"
	"testing"

	"github.com/cucumber/godog"
)

func TestRequestLatencyDiagnosticsFeature(t *testing.T) {
	var records []map[string]any
	suite := godog.TestSuite{Name: "request_latency_diagnostics", Options: &godog.Options{Format: "pretty", Paths: []string{"../../features/request_latency_diagnostics.feature"}, TestingT: t}, ScenarioInitializer: func(sc *godog.ScenarioContext) {
		sc.Step(`^an agent with debug request diagnostics$`, func() { records = nil })
		sc.Step(`^a scripted model calls a tool and then answers$`, func() error { var err error; records, err = runLatencyScript(t.TempDir(), slog.LevelDebug); return err })
		sc.Step(`^the request timings and completion records share unique call identifiers$`, func() error { return checkLatencyRecords(records) })
		sc.Step(`^the diagnostics contain no request or response content$`, func() error { return checkLatencyRecords(records) })
		var warnings []timeoutWarning
		sc.Step(`^an agent logging warnings only$`, func() { warnings = nil })
		sc.Step(`^the model stays silent through the first token retry$`, func() {
			warnings = runTimeoutWarnings(t, 30, 3, slog.LevelWarn)
		})
		sc.Step(`^the warnings identify both steps of the same run and the final refusal$`, func() error {
			if len(warnings) != 2 {
				return fmt.Errorf("expected two timeout warnings: %+v", warnings)
			}
			first, last := warnings[0], warnings[1]
			if first.Recovery != "first_token_retry" || last.Recovery != "refused" || first.Run != last.Run || first.Call == last.Call || first.Step != 1 || last.Step != 2 || first.CallReason != "step" || last.CallReason != "first_token_retry" {
				return fmt.Errorf("incorrect retry correlation: %+v", warnings)
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("request latency diagnostics feature failed")
	}
}
