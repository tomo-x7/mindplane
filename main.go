package main

import (
	"log"
	"os"

	boardserver "github.com/tomo-x7/mindplane/apps/board-server"
)

func main() {
	if err := boardserver.Run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}
