// Package version executes and returns the version string
// for the currently running process.
package version

import (
	"fmt"
	"log"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
	"time"
)

// The value of these vars are set through linker options.
var gitCommit = "Local build"
var buildDate = "Moments ago"
var buildDateUnix = "0"
var gitTag = "Unknown"

var clientName = "Prysm"

// UsePoprysm sets the client identity before starting either role.
func UsePoprysm() {
	clientName = "Poprysm"
	if gitTag == "Unknown" || gitTag == "{STABLE_GIT_TAG}" {
		gitTag = "v3.1.2-popcateum.2"
	}
	if info, ok := debug.ReadBuildInfo(); ok && gitCommit == "Local build" {
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				gitCommit = setting.Value
			}
		}
	}
}

// Poprysm identifies the downstream client and its upstream compatibility baseline.
func Poprysm() string { return BuildData() + " (Prysm v3.1.2)" }

// Version returns the version string of this build.
func Version() string {
	if buildDate == "{DATE}" {
		now := time.Now().Format(time.RFC3339)
		buildDate = now
	}
	if buildDateUnix == "{DATE_UNIX}" {
		buildDateUnix = strconv.Itoa(int(time.Now().Unix()))
	}
	return fmt.Sprintf("%s. Built at: %s", BuildData(), buildDate)
}

// SemanticVersion returns the Major.Minor.Patch version of this build.
func SemanticVersion() string {
	return gitTag
}

// BuildData returns the git tag and commit of the current build.
func BuildData() string {
	// if doing a local build, these values are not interpolated
	if gitCommit == "{STABLE_GIT_COMMIT}" {
		commit, err := exec.Command("git", "rev-parse", "HEAD").Output()
		if err != nil {
			log.Println(err)
		} else {
			gitCommit = strings.TrimRight(string(commit), "\r\n")
		}
	}
	return fmt.Sprintf("%s/%s/%s", clientName, gitTag, gitCommit)
}
