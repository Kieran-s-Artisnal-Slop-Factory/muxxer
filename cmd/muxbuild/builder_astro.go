package main

import (
	"context"
	"fmt"
)

// astroBuilder is the status quo, moved behind the interface unchanged.
//
// Both flags do real work and both override the app's own astro.config: the CLI
// reference says so for each, which is why learn-anywhere-builder builds
// correctly even though its config sets `base` from an environment variable.
// --outDir also keeps the output under runtime/ instead of inside the app's
// source tree, so `git status` in a vendored app stays clean after a build.
type astroBuilder struct{}

func (astroBuilder) Tools() []string { return []string{"npm", "npx"} }

func (astroBuilder) Build(ctx context.Context, env *BuildEnv) error {
	if err := npmInstall(ctx, env); err != nil {
		return err
	}
	npx, err := env.tool("npx")
	if err != nil {
		return err
	}
	args := []string{
		"astro", "build",
		"--base=" + env.Placeholder,
		"--outDir", env.Dist,
	}
	if err := execIn(ctx, env, npx, args, nil); err != nil {
		return fmt.Errorf("astro build: %w", err)
	}
	return nil
}

// Astro's default build.format is 'directory', which is why it has always
// worked here. An app that sets 'file' emits blog/post.html and 404s every
// inner route, and nothing noticed before this check.
func (astroBuilder) Checks() []Check { return []Check{checkServableRoutes} }
