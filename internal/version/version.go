// Package version exposes application build and runtime metadata.
// Version defaults to the current release and can be overridden at link time:
//
//	wails build -ldflags "-X ternterm/internal/version.Version=1.0.0"
//
// Commit and BuildTime are also populated automatically from Go's embedded
// VCS build info when built inside a git repository.
package version

import (
	"runtime"
	"runtime/debug"
)

var (
	Version   = "1.1.0"
	Commit    = ""
	BuildTime = ""
)

type Info struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	BuildTime string `json:"buildTime,omitempty"`
	Dirty     bool   `json:"dirty,omitempty"`
	GoVersion string `json:"goVersion"`
	OS        string `json:"os"`
	Arch      string `json:"arch"`
}

// Current returns the version and build metadata for this binary.
func Current() Info {
	info := Info{
		Version:   Version,
		Commit:    Commit,
		BuildTime: BuildTime,
		GoVersion: runtime.Version(),
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				if info.Commit == "" {
					rev := s.Value
					if len(rev) > 7 {
						rev = rev[:7]
					}
					info.Commit = rev
				}
			case "vcs.time":
				if info.BuildTime == "" {
					info.BuildTime = s.Value
				}
			case "vcs.modified":
				info.Dirty = s.Value == "true"
			}
		}
	}
	return info
}
