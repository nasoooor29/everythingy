package main

import (
	"fmt"
	"os"

	"github.com/nasoooor29/everythingy/cmd/indexery/cmd"
)

func main() {
	if err := cmd.Execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "indexery:", err)
		os.Exit(1)
	}
}
