package plans

import (
	"strings"
	"unicode"
)

// SlugFromName turns a free-form plan title into a ValidateSlug-compatible id.
// Empty or unusable input yields fallback (or "plan" when fallback is empty).
func SlugFromName(name, fallback string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return slugFallback(fallback)
	}
	var b strings.Builder
	lastHyphen := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen && b.Len() > 0 {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return slugFallback(fallback)
	}
	if len(s) > maxSlugLen {
		s = strings.Trim(s[:maxSlugLen], "-")
	}
	if ValidateSlug(s) != nil {
		return slugFallback(fallback)
	}
	return s
}

func slugFallback(fallback string) string {
	fb := strings.TrimSpace(fallback)
	if fb == "" {
		fb = "plan"
	}
	if ValidateSlug(fb) != nil {
		return "plan"
	}
	return fb
}

// FormatMarkdown builds the .plan.md content of a plan handed over in parts
// (another agent's plan): Format's frontmatter and body, with the default
// name for a plan that has none, the name as the body of a plan with no
// text, todos with no text left out and a todo with no status pending.
func FormatMarkdown(name, overview, body string, todos []TodoItem) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultPlanName
	}
	var kept todoList
	for _, t := range todos {
		t = normalizeTodoItem(t)
		if t.Content == "" {
			continue
		}
		if t.Status == "" {
			t.Status = "pending"
		}
		kept = append(kept, t)
	}
	body = strings.TrimSpace(body)
	if body == "" {
		body = name
	}
	return Format(Frontmatter{Name: name, Overview: strings.TrimSpace(overview), Todos: kept}, body)
}
