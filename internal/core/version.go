package core

// Version of this build, set by the build scripts:
//
//	go build -ldflags "-X lansync/internal/core.Version=1.2.3" ./cmd/lansync
//
// A build without it is "dev": it never checks for updates by itself.
var Version = "dev"
