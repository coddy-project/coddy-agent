package fs

import "github.com/EvilFreelancer/coddy-agent/internal/tooling"

func publishFileEdit(env *tooling.Env, event, path, before, after string) {
	if env != nil && env.PublishFileEdit != nil {
		env.PublishFileEdit(event, path, before, after)
	}
}
