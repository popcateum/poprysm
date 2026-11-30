package main

import (
	"fmt"
	"os"

	"github.com/OffchainLabs/prysm/v7/cmd/beacon-chain/app"
)

func main() {
	if err := app.Run(os.Args, false); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
