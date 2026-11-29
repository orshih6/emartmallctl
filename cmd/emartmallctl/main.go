// Command emartmallctl searches emartmall.mn and manages your cart, wishlist
// and orders there. It never checks out or pays.
package main

import (
	"os"

	"github.com/orshih6/emartmallctl/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
