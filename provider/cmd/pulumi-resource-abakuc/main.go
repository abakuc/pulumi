package main

import (
	"context"
	"fmt"
	"os"

	"github.com/abakuc/pulumi/provider"
	p "github.com/pulumi/pulumi-go-provider"
)

var version = "0.0.0-dev"

func main() {
	if err := p.RunProvider(context.Background(), "abakuc", version, provider.New()); err != nil {
		fmt.Fprintln(os.Stderr, "Abakuc provider failed")
		os.Exit(1)
	}
}
