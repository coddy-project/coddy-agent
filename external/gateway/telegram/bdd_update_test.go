//go:build gateway || gateway.telegram

package telegram

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EvilFreelancer/coddy-agent/internal/config"
	tgfake "github.com/EvilFreelancer/tgfake/pkg/server"
	"github.com/cucumber/godog"
)

func TestTelegramUpdateFeature(t *testing.T) {
	suite := godog.TestSuite{Name: "telegram-update", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var f *fakeAPI
		var b *Bot
		var svc *fakeUpdateService
		var marker string
		var requested bool
		sc.Step(`^a Telegram admin and an available update$`, func() error {
			f = openFakeAPI(tgfake.Options{})
			svc = &fakeUpdateService{}
			marker = filepath.Join(t.TempDir(), "restart.json")
			b = New(&config.TelegramGatewayConfig{Admins: []int64{1}, DefaultAccess: config.AccessAll}, nil, "", slog.New(slog.NewTextHandler(io.Discard, nil)), "", nil)
			b.SetUpdates(svc, func() error { requested = true; return nil }, marker)
			return nil
		})
		sc.Step(`^the admin asks for an update and presses Update$`, func() error {
			b.processMessage(context.Background(), f.api, f.userMessage(10, 1, "/update"), "")
			cb, err := f.tap(10, 1, "Update")
			if err != nil {
				return err
			}
			b.handleCallback(context.Background(), f.api, cb)
			return nil
		})
		sc.Step(`^the bot offers a restart and warns about running sessions$`, func() error {
			if !strings.Contains(f.fake.Chat(10).Text(), "running sessions") {
				return fmt.Errorf("missing warning")
			}
			_, _, ok := f.fake.Chat(10).FindButton("Restart now")
			if !ok {
				return fmt.Errorf("missing restart button")
			}
			return nil
		})
		sc.Step(`^the admin presses Restart now$`, func() error {
			cb, err := f.tap(10, 1, "Restart now")
			if err != nil {
				return err
			}
			b.handleCallback(context.Background(), f.api, cb)
			return nil
		})
		sc.Step(`^the restart is requested and the next process reports the version$`, func() error {
			if !requested {
				return fmt.Errorf("restart not requested")
			}
			data, err := os.ReadFile(marker)
			if err != nil {
				return err
			}
			old := updateProcessID
			updateProcessID = "next-process"
			defer func() { updateProcessID = old }()
			svc.current = "2.0"
			b.reportUpdateRestart(f.api)
			if !strings.Contains(f.fake.Chat(10).Text(), "Updated to 2.0") {
				return fmt.Errorf("missing report; marker %s", data)
			}
			if _, err = os.Stat(marker); !os.IsNotExist(err) {
				return fmt.Errorf("marker not removed: %v", err)
			}
			return nil
		})
		sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
			if f != nil {
				f.close()
			}
			return ctx, nil
		})
	}, Options: &godog.Options{Format: "pretty", Paths: []string{"../../../features/telegram_update.feature"}, TestingT: t, Strict: true}}
	if suite.Run() != 0 {
		t.Fatal("telegram update feature failed")
	}
}
