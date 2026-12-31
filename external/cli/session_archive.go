//go:build cli

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/EvilFreelancer/coddy-agent/internal/session"
	"github.com/EvilFreelancer/coddy-agent/internal/sessioncmd"
)

type archiveBackend interface {
	ExportSessionArchive(context.Context, string, io.Writer) (session.ArchiveInfo, error)
	MergeSessionArchive(context.Context, string, io.Reader) (session.ArchiveInfo, error)
	RestoreSessionArchive(context.Context, string, string, io.Reader) (session.ArchiveInfo, error)
}

type archiveHistoryBackend interface {
	ReplaySessionArchiveHistory(context.Context, string, func()) error
}

type archiveWord struct {
	text  string
	start int
	end   int
}

// Archive commands are not shell input. Backslashes are literal; double a
// matching quote inside a quoted value to include it in the name.
func archiveWords(input string) (words []archiveWord, unterminated bool) {
	var word strings.Builder
	var quote rune
	start, skip := -1, -1
	for i, r := range input {
		if i == skip {
			continue
		}
		if quote == 0 && unicode.IsSpace(r) {
			if start >= 0 {
				words = append(words, archiveWord{word.String(), start, i})
				word.Reset()
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
		if quote != 0 {
			if r == quote {
				if i+1 < len(input) && rune(input[i+1]) == r {
					word.WriteRune(r)
					skip = i + 1
					continue
				}
				quote = 0
			} else {
				word.WriteRune(r)
			}
		} else if (r == '\'' || r == '"') && (word.Len() == 0 || strings.HasSuffix(word.String(), "=")) {
			quote = r
		} else {
			word.WriteRune(r)
		}
	}
	if start >= 0 {
		words = append(words, archiveWord{word.String(), start, len(input)})
	}
	return words, quote != 0
}

func archiveZIP(path string) bool { return strings.HasSuffix(strings.ToLower(path), ".zip") }

func (a *App) dispatchArchive(cmd, text string) bool {
	words, unfinished := archiveWords(text)
	args := make([]string, 0, len(words))
	for _, w := range words {
		args = append(args, w.text)
	}
	var path, project string
	var err error
	if cmd == "export" {
		if len(args) == 0 {
			return false
		}
		if strings.EqualFold(args[0], "zip") {
			args = args[1:]
			if len(args) == 0 {
				path = "coddy-session.zip"
			}
		} else {
			if _, ok := session.ParseExportFormat(args[0]); ok {
				return false
			}
			if !archiveZIP(args[len(args)-1]) {
				return false
			}
		}
		switch len(args) {
		case 0:
		case 1:
			path = args[0]
		default:
			err = errors.New("usage: /export [zip] <path>")
		}
		if path == "" && err == nil {
			err = errors.New("archive path is empty")
		}
	} else {
		path, project, err = sessioncmd.ParseImport(args)
	}
	if unfinished {
		err = errors.New("unterminated quoted archive argument")
	}
	if err != nil {
		a.appendStatus(roleError, err.Error())
		return true
	}
	a.startArchive(cmd, path, project)
	return true
}

func (a *App) archiveClientFolder() (string, error) {
	if a.remoteURL != "" {
		return os.Getwd()
	}
	if st := a.mgr.SessionByID(a.sessionID); st != nil {
		return st.GetCWD(), nil
	}
	if a.headerCWD != "" && !a.serviceBacked() {
		return a.headerCWD, nil
	}
	return a.config().Paths.CWD, nil
}

func (a *App) startArchive(cmd, path, project string) {
	if a.archiveStop != nil || a.switching || a.turnActive || a.remoteTurnActive || a.shellActive || a.sessionID == "" {
		a.appendStatus(roleWarning, "Session is busy; wait before running an archive command")
		return
	}
	b, ok := a.mgr.(archiveBackend)
	if !ok {
		a.appendStatus(roleError, "Session archives are unavailable on this backend")
		return
	}
	var history archiveHistoryBackend
	if cmd == "import" && project == "" {
		history, ok = a.mgr.(archiveHistoryBackend)
		if !ok {
			a.appendStatus(roleError, "Session archive append is unavailable on this backend")
			return
		}
	}
	if !filepath.IsAbs(path) {
		cwd, err := a.archiveClientFolder()
		if err != nil {
			a.appendStatus(roleError, err.Error())
			return
		}
		path = filepath.Join(cwd, path)
	}
	id := a.sessionID
	ctx, cancel := context.WithCancel(a.workCtx)
	a.archiveStop = cancel
	a.appendStatus(roleDim, "Working on session archive (escape to cancel)…")
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer cancel()
		info, err := runArchive(ctx, b, cmd, id, path, project)
		if err == nil && history != nil {
			if refreshErr := a.replayMergedArchive(ctx, history, id); refreshErr != nil {
				err = fmt.Errorf("archive imported, but history could not be refreshed: %w", refreshErr)
			}
		}
		a.postUI(func() {
			a.archiveStop = nil
			if a.sessionID != id {
				return
			}
			switch {
			case err != nil:
				a.appendStatus(roleError, fmt.Sprintf("%s: %v", cmd, err))
			case cmd == "export":
				a.appendStatus(roleDim, fmt.Sprintf("Exported session archive to %s (%d entries)", path, info.Entries))
			case project != "":
				a.appendStatus(roleDim, fmt.Sprintf("Restored session %s (%d entries). Resume with /resume %s", info.ID, info.Entries, info.ID))
			default:
				a.appendStatus(roleDim, fmt.Sprintf("Imported session archive from %s (%d entries)", path, info.Entries))
			}
		})
	}()
}

func runArchive(ctx context.Context, b archiveBackend, cmd, id, path, project string) (info session.ArchiveInfo, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if cmd == "export" {
		err = sessioncmd.WriteArchive(path, func(w io.Writer) error {
			var err error
			info, err = b.ExportSessionArchive(ctx, id, w)
			if err != nil {
				return err
			}
			return ctx.Err()
		})
		return
	}
	f, err := sessioncmd.OpenArchive(path)
	if err != nil {
		return info, err
	}
	defer func() { _ = f.Close() }()
	if project != "" {
		return b.RestoreSessionArchive(ctx, id, project, f)
	}
	return b.MergeSessionArchive(ctx, id, f)
}

func (a *App) replayMergedArchive(ctx context.Context, backend archiveHistoryBackend, id string) error {
	return backend.ReplaySessionArchiveHistory(ctx, id, func() {
		a.postUI(func() {
			if a.sessionID == id {
				a.resetTranscriptRows()
			}
		})
	})
}
