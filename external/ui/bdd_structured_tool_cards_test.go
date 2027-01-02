//go:build http && ui

package ui

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/tools"
	"github.com/cucumber/godog"
)

// The Vitest case exercises both locales. Keep its inventory in step with the
// actual registry, including tools enabled by optional build tags.
func TestBuiltinToolPreviewInventory(t *testing.T) {
	data, err := os.ReadFile("src/ui/messages/builtinTools.json")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := json.Unmarshal(data, &names); err != nil {
		t.Fatal(err)
	}
	for _, name := range tools.KnownToolNames() {
		if !slices.Contains(names, name) {
			t.Errorf("missing tool preview coverage for %s", name)
		}
	}
}

func TestStructuredToolCardsFeature(t *testing.T) {
	const testFile = "src/ui/messages/StructuredToolCard.test.tsx"
	const previewFile = "src/ui/messages/BuiltinToolPreview.test.tsx"
	const taskFile = "src/ui/messages/BackgroundTaskToolCard.test.tsx"
	const viewportCSS = "src/ui/chat/permissionPreviewViewportCss.test.ts"
	steps := map[string][2]string{
		`^the swarm card pairs each task with its node and answer without raw JSON$`:        {previewFile, "dispatch uses one peer row per assignment and decodes script strings only"},
		`^the inbox card shows the sender and the literal message in a peer row$`:           {previewFile, "swarm inbox uses the peer layout and keeps messages literal"},
		`^a steering call shows the recipient, message, queue receipt and transcript link$`: {"src/ui/messages/SteerCard.test.tsx", "steering reads as one message to the named child"},
		`^a call with fields does not repeat the summary in a box title$`:                   {previewFile, "the summary owns the action, the card starts with the fields"},
		`^a command shows the task row inside the disclosure$`:                              {taskFile, "run_command renders the panel task row only inside the expanded call"},
		`^a subagent shows the task row inside the disclosure$`:                             {taskFile, "spawn_agent renders the panel task row only inside the expanded call"},
		`^the list uses the task panel rows without controls$`:                              {taskFile, "background list renders the panel task identity in a read-only row"},
		`^a command launch expands and folds inside one task card$`:                         {taskFile, "a command launch opens its output on demand and folds independently"},
		`^the output uses the same open task card as the panel$`:                            {taskFile, "the transcript and panel share the whole open task card"},
		`^a status check keeps the status at the time and the output$`:                      {taskFile, "background output keeps the historical status and captured output"},
		`^every built-in tool has an action label in each language$`:                        {previewFile, "every built-in tool has an action label in each language"},
		`^the browser call and permission show the same localized action and destination$`:  {previewFile, "the browser call and permission show the same localized action and destination"},
		`^the model switch card shows the model, reasoning and lifetime$`:                   {testFile, "switch_model names the choice and lifetime"},
		`^the HTTP card separates the request and response and masks credentials$`:          {testFile, "http_request separates response status, headers and body and masks credentials"},
		`^the HTTP card names the real address, the proxy and the certificate check$`:       {testFile, "http_request shows every setting that changes where it goes and what it trusts"},
		`^the background task card lists task ids and states$`:                              {testFile, "background_list separates each task's id, state and detail"},
		`^the preview server card links to its address$`:                                    {testFile, "preview_server exposes its address as a link"},
		`^the documentation search card lists matching sections$`:                           {testFile, "documentation search displays references as rows"},
		`^the documentation read card renders the section with a link to the reader$`:       {testFile, "documentation read renders the section and links to the reader"},
		`^the plan cards show the list, document and saved identity$`:                       {testFile, "plan list, read and write have plan-specific bodies"},
		`^the session filing card shows the title, the tags and what changed$`:              {testFile, "session_describe shows the title, the tags and what changed"},
		`^the configuration card shows its answer as fields$`:                               {testFile, "config tools read their JSON answer as fields, with secrets as the server redacted them"},
		`^the memory cards render notes and list hits$`:                                     {testFile, "memory notes render as Markdown and search hits as rows"},
		`^the MCP card shows its arguments and a JSON answer as fields$`:                    {testFile, "an MCP call shows its arguments as fields and a JSON answer as fields"},
		`^the MCP card renders a Markdown answer as a document$`:                            {testFile, "an MCP answer written in Markdown renders as a document"},
		`^the MCP card shows an id past 2\^53 and a repeated key as the server wrote them$`: {testFile, "an MCP answer shows every number as the server wrote it"},
		`^the MCP card shows a JSON array answer as the server's own text, indented$`:       {testFile, "an MCP answer that is a JSON array is the server's text, indented"},
		`^the phone cap never reaches a command block$`:                                     {viewportCSS, "the phone cap never reaches a static viewport"},
	}
	suite := godog.TestSuite{
		Name: "structured_tool_cards",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			for pattern, target := range steps {
				file, name := target[0], target[1]
				sc.Step(pattern, func() error { return runVitestScenario(file, name) })
			}
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"../../features/structured_tool_cards.feature"},
			TestingT: t,
			Strict:   true,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("structured tool cards feature failed")
	}
}
