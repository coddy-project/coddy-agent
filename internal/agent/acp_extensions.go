package agent

// ACP client extensions register here so a `coddy serve` / agent loop that
// imports this package loads them. The llm package never imports a concrete
// extension (that would pull Cursor into every ACP process); each extension
// package registers itself, and resolveACPSpec only instantiates the names
// the provider row asked for.

import "github.com/EvilFreelancer/coddy-agent/internal/llm/acpcursor"

func init() {
	acpcursor.Register()
}
