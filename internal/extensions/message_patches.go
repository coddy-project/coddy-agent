package extensions

import (
	"errors"

	"github.com/EvilFreelancer/coddy-agent/internal/acp"
)

func ApplyMessagePatches(content string, patches []acp.MessagePatch) (string, error) {
	current := []rune(content)
	for _, patch := range patches {
		switch patch.Op {
		case "append":
			if patch.Start != nil || patch.End != nil {
				return content, errors.New("append patch cannot carry a range")
			}
			current = append(current, []rune(patch.Text)...)
		case "replace":
			if patch.Start == nil || patch.End == nil {
				return content, errors.New("replace patch requires start and end")
			}
			start, end := *patch.Start, *patch.End
			if start < 0 || end < start || end > len(current) {
				return content, errors.New("replace patch is outside the message")
			}
			next := make([]rune, 0, start+len([]rune(patch.Text))+len(current)-end)
			next = append(next, current[:start]...)
			next = append(next, []rune(patch.Text)...)
			next = append(next, current[end:]...)
			current = next
		case "clear":
			if patch.Start != nil || patch.End != nil {
				return content, errors.New("clear patch cannot carry a range")
			}
			current = nil
		default:
			return content, errors.New("unknown message patch operation")
		}
		if len(string(current)) > 1<<20 {
			return content, errors.New("patched message exceeds 1 MiB")
		}
	}
	return string(current), nil
}

func MessagePatchDiff(before, after string) []acp.MessagePatch {
	if before == after {
		return nil
	}
	oldRunes, newRunes := []rune(before), []rune(after)
	prefix := 0
	for prefix < len(oldRunes) && prefix < len(newRunes) && oldRunes[prefix] == newRunes[prefix] {
		prefix++
	}
	oldEnd, newEnd := len(oldRunes), len(newRunes)
	for oldEnd > prefix && newEnd > prefix && oldRunes[oldEnd-1] == newRunes[newEnd-1] {
		oldEnd--
		newEnd--
	}
	text := string(newRunes[prefix:newEnd])
	if prefix == len(oldRunes) {
		return []acp.MessagePatch{{Op: "append", Text: text}}
	}
	start, end := prefix, oldEnd
	return []acp.MessagePatch{{Op: "replace", Start: &start, End: &end, Text: text}}
}
