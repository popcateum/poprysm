package main

import (
	"os"

	"github.com/prysmaticlabs/prysm/v3/cmd/validator/app"
	"github.com/sirupsen/logrus"
)

func main() {
	if err := app.Run(os.Args, false); err != nil {
		logrus.WithField("prefix", "main").Error(err)
	}
}
