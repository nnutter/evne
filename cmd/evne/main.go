package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"charm.land/fang/v2"

	"github.com/nnutter/evne/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=vX.Y.Z".
var version string

func resolveVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && hasBuildVersion(info.Main.Version) {
		return info.Main.Version
	}
	return "dev"
}

func hasBuildVersion(v string) bool {
	return isTaggedVersion(v) && isReleasedVersion(v)
}

func isTaggedVersion(v string) bool {
	return v != ""
}

func isReleasedVersion(v string) bool {
	return v != "(devel)"
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	v := resolveVersion()
	if err := fang.Execute(ctx, cli.New(v), fang.WithVersion(v)); err != nil {
		os.Exit(1)
	}
}
