package main

import (
	"log"

	common "github.com/acme/platform/libs/go-common"
)

func main() {
	if err := common.Retry(5, sendPending); err != nil {
		log.Println(err)
	}
}

func sendPending() error { return nil }
