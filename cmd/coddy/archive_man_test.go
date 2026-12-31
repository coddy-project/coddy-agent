package main

import (
	"strings"
	"testing"
)

func TestPackagingManSessionArchiveExamples(t *testing.T) {
	man := strings.ReplaceAll(readRepoFile(t, "../../packaging/man/coddy.1"), `\-`, "-")
	for _, example := range []string{
		`/export team.zip`,
		`/import team.zip`,
		`/import -p "My Project" team.zip`,
		`/resume <id>`,
		`coddy sessions export sess_example --format zip --out team.zip`,
		`coddy sessions import --project "My Project" team.zip`,
		`coddy sessions import /tmp/team.zip -p ./project`,
		`coddy cli --session-id sess_restored`,
	} {
		if !strings.Contains(man, example) {
			t.Errorf("man page omits archive example %q", example)
		}
	}
}
