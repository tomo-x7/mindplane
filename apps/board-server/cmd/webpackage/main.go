package main

import (
	"flag"
	"log"

	"github.com/tomo-x7/mindplane/apps/board-server/internal/disk"
	"github.com/tomo-x7/mindplane/apps/board-server/internal/webrelease"
)

func main() {
	dist := flag.String("dist", "apps/web/dist", "built Web UI directory")
	version := flag.String("version", "", "release version")
	key := flag.String("key", "", "Ed25519 private key in PEM format")
	out := flag.String("out", "", "output zip filename")
	flag.Parse()
	if *version == "" || *key == "" || *out == "" {
		log.Fatal("-version, -key and -out are required")
	}
	archive, signature, err := webrelease.BuildPackage(*dist, *version, *key)
	if err != nil {
		log.Fatal(err)
	}
	if err := disk.WriteAtomic(*out, archive); err != nil {
		log.Fatal(err)
	}
	if err := disk.WriteAtomic(*out+".sig", []byte(signature+"\n")); err != nil {
		log.Fatal(err)
	}
}
