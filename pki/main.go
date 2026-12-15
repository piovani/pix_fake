package main

import (
	"errors"
	"fmt"
	"os"
	"time"

	"pixfake/pki/internal/cli"
)

func main() {
	if err := cli.Run(os.Args[1:], os.Stdout, time.Now); err != nil {
		fmt.Fprintln(os.Stderr, "pki:", err)
		if errors.Is(err, cli.ErrUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}
