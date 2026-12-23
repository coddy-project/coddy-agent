//go:build gateway || gateway.telegram

package telegram

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/EvilFreelancer/coddy-agent/internal/gitws"
	"github.com/EvilFreelancer/coddy-agent/internal/update"
	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const callbackActionUpdate = "update"

const windowsUpdateExitNote = "Update staged. Exit Coddy manually so the Windows update helper can replace the executable. Start Coddy again after the update unless it runs as a Windows service. Running sessions must be continued manually; background tasks and preview servers will stop."

var updateProcessID = fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())

// UpdateService is the server update service used by the bot.
type UpdateService interface {
	Status() update.Status
	Check(context.Context) (update.Status, error)
	Install(context.Context, string) error
}

// SetUpdates connects the bot to the server's update service and restart operation.
func (b *Bot) SetUpdates(service UpdateService, restart func() error, marker string) {
	b.updates, b.restartUpdate, b.updateMarker = service, restart, marker
}

func updatePayload(action, version string) string {
	prefix := callbackActionUpdate + ":" + action + ":"
	return action + ":" + callbackValue(len(prefix), version)
}

func (b *Bot) handleUpdateCommand(ctx context.Context, bot *tgbotapi.BotAPI, msg *tgbotapi.Message) {
	if b.updates == nil {
		b.reply(bot, msg.Chat.ID, msg.MessageID, "Updates are unavailable on this server.")
		return
	}
	s, err := b.updates.Check(ctx)
	if err != nil {
		b.reply(bot, msg.Chat.ID, msg.MessageID, "Update check failed: "+err.Error())
		return
	}
	notes := []rune(strings.TrimSpace(s.Notes))
	if len(notes) > 2000 {
		notes = notes[:2000]
		notes = append(notes, []rune("...")...)
	}
	text := fmt.Sprintf("%s -> %s\nRoute: %s", s.Current, s.Latest, s.Install.Route)
	if s.Install.Reason != "" {
		text += "\n" + s.Install.Reason
	}
	if s.Install.Command != "" {
		text += "\n" + s.Install.Command
	}
	if len(notes) > 0 {
		text += "\n\n" + string(notes)
	}
	m := tgbotapi.NewMessage(msg.Chat.ID, text)
	m.ReplyToMessageID = msg.MessageID
	if s.Available && s.Install.CanInstall && s.Latest != "" {
		m.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Update", callbackActionUpdate+":"+updatePayload("install", s.Latest))))
	} else if s.Phase == update.PhaseInstalled && s.Latest != "" {
		if s.Install.Route == update.RouteWindows {
			m.Text += "\n" + windowsUpdateExitNote
		} else {
			m.Text += "\nRestarting pauses running sessions; continue them manually. Background tasks and preview servers will stop."
			m.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Restart now", callbackActionUpdate+":"+updatePayload("restart", s.Latest))))
		}
	}
	if _, err := bot.Send(m); err != nil {
		b.log.Warn("telegram: send update status", "err", err)
	}
}

type updateRestartMarker struct {
	ChatID   int64
	Expected string
	Process  string
}

func (b *Bot) handleUpdateCallback(ctx context.Context, bot *tgbotapi.BotAPI, cb *tgbotapi.CallbackQuery, payload string) {
	if b.updates == nil {
		b.replyToTap(bot, cb, "Updates are unavailable on this server.")
		return
	}
	action, version, ok := strings.Cut(payload, ":")
	s := b.updates.Status()
	if !ok || s.Latest == "" || version != callbackValue(len(callbackActionUpdate)+1+len(action)+1, s.Latest) {
		b.replyToTap(bot, cb, "This update button is stale. Use /update again.")
		return
	}
	switch action {
	case "install":
		if !s.Available || !s.Install.CanInstall {
			b.replyToTap(bot, cb, "This update is no longer available for installation.")
			return
		}
		if err := b.updates.Install(ctx, s.Latest); err != nil {
			b.replyToTap(bot, cb, "Update failed: "+err.Error())
			return
		}
		if s.Install.Route == update.RouteWindows {
			b.replyToTap(bot, cb, windowsUpdateExitNote)
			return
		}
		m := tgbotapi.NewMessage(cb.Message.Chat.ID, "Update installed. Restarting pauses all running sessions; continue them manually. Background tasks and preview servers will stop.")
		m.ReplyToMessageID = cb.Message.MessageID
		m.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(tgbotapi.NewInlineKeyboardRow(tgbotapi.NewInlineKeyboardButtonData("Restart now", callbackActionUpdate+":"+updatePayload("restart", s.Latest))))
		if _, err := bot.Send(m); err != nil {
			b.log.Warn("telegram: send restart prompt", "err", err)
		}
	case "restart":
		if s.Install.Route == update.RouteWindows {
			b.replyToTap(bot, cb, windowsUpdateExitNote)
			return
		}
		if s.Phase != update.PhaseInstalled || b.restartUpdate == nil || b.updateMarker == "" {
			b.replyToTap(bot, cb, "Restart is unavailable. Use /update again.")
			return
		}
		marker := updateRestartMarker{ChatID: cb.Message.Chat.ID, Expected: s.Latest, Process: updateProcessID}
		data, err := json.Marshal(marker)
		if err == nil {
			err = os.MkdirAll(filepath.Dir(b.updateMarker), 0700)
		}
		if err == nil {
			var f *os.File
			f, err = os.OpenFile(b.updateMarker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err == nil {
				_, err = f.Write(data)
				if closeErr := f.Close(); err == nil {
					err = closeErr
				}
				if err != nil {
					_ = os.Remove(b.updateMarker)
				}
			}
		}
		if err != nil {
			b.replyToTap(bot, cb, "Cannot save restart notification: "+err.Error())
			return
		}
		if err = b.restartUpdate(); err != nil {
			if removeErr := os.Remove(b.updateMarker); removeErr != nil {
				b.log.Warn("telegram: remove restart marker", "err", removeErr)
			}
			b.replyToTap(bot, cb, "Restart failed: "+err.Error())
		}
	default:
		b.replyToTap(bot, cb, "Unknown update action.")
	}
}

func (b *Bot) reportUpdateRestart(bot *tgbotapi.BotAPI) {
	if b.updates == nil || b.updateMarker == "" {
		return
	}
	root, err := os.OpenRoot(filepath.Dir(b.updateMarker))
	if err != nil {
		if !os.IsNotExist(err) {
			b.log.Warn("telegram: open restart directory", "err", err)
		}
		return
	}
	defer func() { _ = root.Close() }()
	name := filepath.Base(b.updateMarker)
	f, err := gitws.OpenRegularIn(root, name)
	if err != nil {
		if !os.IsNotExist(err) {
			b.log.Warn("telegram: open restart marker", "err", err)
		}
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	_ = f.Close()
	if err != nil {
		b.log.Warn("telegram: read restart marker", "err", err)
		return
	}
	var m updateRestartMarker
	if len(data) > 4096 || json.Unmarshal(data, &m) != nil || m.ChatID == 0 || m.Process == "" || m.Expected == "" {
		b.log.Warn("telegram: invalid restart marker")
		if err := root.Remove(name); err != nil {
			b.log.Warn("telegram: remove invalid restart marker", "err", err)
		}
		return
	}
	if m.Process == updateProcessID {
		return
	}
	current := b.updates.Status().Current
	text := "Updated to " + current
	if current != m.Expected {
		text = fmt.Sprintf("Update restart completed, but the version is %s instead of %s.", current, m.Expected)
	}
	if _, err = bot.Send(tgbotapi.NewMessage(m.ChatID, text)); err != nil {
		b.log.Warn("telegram: send restart report", "err", err)
	}
	if err = root.Remove(name); err != nil {
		b.log.Warn("telegram: remove restart marker", "err", err)
	}
}
