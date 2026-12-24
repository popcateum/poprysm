package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// Each invocation gets its own process, as both upstream CLIs configure global flags.
func TestCommand(t *testing.T) {
	if os.Getenv("POPRYSM_CLI_TEST") == "1" {
		version.UsePoprysm()
		for i, arg := range os.Args {
			if arg == "--" {
				if err := run(os.Args[i+1:]); err != nil {
					t.Fatal(err)
				}
				return
			}
		}
		t.Fatal("missing CLI arguments")
	}
	cases := []struct {
		args []string
		want []string
		fail bool
	}{
		{[]string{"--version"}, []string{"Poprysm/", "Prysm v7.5.0-rc.2"}, false},
		{[]string{"beacon", "--help"}, []string{"poprysm beacon", "127.0.0.1:9551", "32000", "33000", "33500", "34000", "35050", "8905000", "beacon.popdisco.popcateum.org"}, false},
		{[]string{"validator", "--help"}, []string{"poprysm validator", "127.0.0.1:34000", "35051"}, false},
		{[]string{"validator", "accounts", "import", "--help"}, []string{"poprysm validator accounts import", "--keys-dir", "--wallet-dir"}, false},
		{[]string{"popcorn"}, []string{"unknown command"}, true},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestCommand$", "--"}, tc.args...)...)
			cmd.Env = append(os.Environ(), "POPRYSM_CLI_TEST=1")
			data, err := cmd.CombinedOutput()
			if tc.fail != (err != nil) {
				t.Fatalf("command returned %v: %s", err, data)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("output missing %q", want)
				}
			}
		})
	}
}
