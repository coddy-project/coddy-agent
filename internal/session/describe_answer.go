package session

import (
	"strings"
	"unicode/utf8"
)

func describeFallbackTitle(words []string) string {
	if len(words) == 0 {
		return ""
	}
	n := min(8, len(words))
	return strings.Join(words[:n], " ")
}

func describeClampWords(s string, maxWords int) string {
	w := strings.Fields(s)
	if len(w) <= maxWords {
		return strings.Join(w, " ")
	}
	return strings.Join(w[:maxWords], " ")
}

func describeStripLineNoise(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "- ")
	s = strings.TrimPrefix(s, "* ")
	s = strings.Trim(s, `"'“”„`)
	for strings.HasPrefix(s, "**") {
		s = strings.TrimPrefix(s, "**")
		if i := strings.Index(s, "**"); i >= 0 {
			s = strings.TrimSpace(s[:i] + s[i+2:])
		} else {
			break
		}
	}
	return strings.TrimSpace(s)
}

// describeTagsPrefix is how the title prompt asks for the labels. The tags ride
// on the request that already names the conversation, so a session is filed
// without a second call to the model.
const describeTagsPrefix = "tags:"

// describeSplitTagsLine takes the tag line out of the model answer and returns
// what is left for the phrase. A model that ignored the instruction leaves no
// such line and gets exactly the behaviour it had before tags existed: the
// title is what matters, the tags are a bonus.
func describeSplitTagsLine(raw string) (rest string, tags []string) {
	kept := make([]string, 0, 4)
	for _, line := range strings.Split(raw, "\n") {
		trimmed := describeStripLineNoise(line)
		// The prefix is ASCII, so it is matched case-insensitively on the head of
		// the original line and cut at its own fixed length. Measuring the offset
		// on a lower-cased copy would be wrong: case folding changes how many
		// bytes a rune takes (Ⱥ is two, ⱥ is three), so the offset can land
		// inside a rune, or before the start of the string.
		if len(trimmed) >= len(describeTagsPrefix) &&
			strings.EqualFold(trimmed[:len(describeTagsPrefix)], describeTagsPrefix) {
			tags = append(tags, ParseTagList(trimmed[len(describeTagsPrefix):])...)
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), NormalizeTags(tags)
}

// describePickPhraseFromLLM picks a usable title from model output. Some models emit a junk first line (e.g. "Po") then the real phrase.
func describePickPhraseFromLLM(llmRaw string, userWords []string) string {
	trimmed := strings.TrimSpace(llmRaw)
	if trimmed == "" {
		return describeFallbackTitle(userWords)
	}
	type scored struct {
		text  string
		words int
		chars int
	}
	var cands []scored
	for _, line := range strings.Split(trimmed, "\n") {
		part := describeStripLineNoise(line)
		if part == "" || describeIsAnswerLine(part) {
			continue
		}
		fw := strings.Fields(part)
		if len(fw) == 0 {
			continue
		}
		joined := strings.Join(fw, " ")
		cands = append(cands, scored{
			text:  joined,
			words: len(fw),
			chars: utf8.RuneCountInString(joined),
		})
	}
	bestText := ""
	bestScore := 0
	substantial := func(c scored) bool {
		if c.words >= 3 {
			return true
		}
		return c.words >= 2 && c.chars >= 12
	}
	for _, c := range cands {
		if !substantial(c) {
			continue
		}
		score := c.words*120 + min(c.chars, 140)
		if score > bestScore {
			bestScore = score
			bestText = c.text
		}
	}
	if bestText == "" && len(cands) > 0 {
		longest := ""
		for _, c := range cands {
			if c.chars > utf8.RuneCountInString(longest) {
				longest = c.text
			}
		}
		if utf8.RuneCountInString(longest) >= 8 {
			bestText = longest
		}
	}
	if bestText == "" || utf8.RuneCountInString(bestText) < 4 {
		return describeFallbackTitle(userWords)
	}
	return describeClampWords(bestText, 12)
}

// describeAnswerOpeners are how a model's answer to a message begins, as
// opposed to a title for it: a refusal, an apology, a complaint that an image
// or a file did not come, a request for more. A title is a phrase about the
// request and does not start in the first person or with a plea.
var describeAnswerOpeners = []string{
	"i'm ", "i am ", "i can", "i don't", "i do not", "i'd ", "i would ", "i need ",
	"sorry", "unfortunately", "as an ai",
	"no image", "no picture", "no file", "no attachment", "there is no ", "there's no ", "there are no ",
	"please provide", "please upload", "please attach", "please share", "please send",
	"it seems", "it looks like",
	"я не ", "к сожалению", "извините", "простите", "пожалуйста, ", "не вижу", "нет изображения",
}

// describeIsAnswerLine reports whether a line of a model reply answers the
// message instead of naming it. Such a line is never a title: the chat falls
// back to the user's own words rather than read "No image has been provided".
func describeIsAnswerLine(line string) bool {
	l := strings.ToLower(strings.ReplaceAll(line, "’", "'"))
	for _, opener := range describeAnswerOpeners {
		if strings.HasPrefix(l, opener) {
			return true
		}
	}
	return false
}
