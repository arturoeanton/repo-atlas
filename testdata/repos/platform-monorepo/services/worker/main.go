package main

import (
	"log"

	common "github.com/acme/platform/libs/go-common"
)

func main() {
	if err := common.Retry(3, processQueue); err != nil {
		log.Fatal(err)
	}
}

func processQueue() error { return nil }
