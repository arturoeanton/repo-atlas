package httpapi

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
)

// Config holds optional overrides.
type Config struct {
	Workers int `json:"workers"`
}

// loadConfig ignores a malformed file silently.
func loadConfig(b []byte) Config {
	var cfg Config
	json.Unmarshal(b, &cfg) // want: ignored-error
	return cfg
}

// loadOverrides documents why the error is ignored.
func loadOverrides(b []byte) Config {
	var cfg Config
	json.Unmarshal(b, &cfg) //nolint:errcheck // overrides are optional
	return cfg
}

// cleanup is best effort: the file may already be gone.
func cleanup(path string) {
	_ = os.Remove(path) // best effort
}

// serve closes the connection when done.
func serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	log.Printf("serving %s", conn.RemoteAddr())
}

// workers parses the count; zero means default.
func workers(s string) int {
	n, _ := strconv.Atoi(s) // want: ignored-error
	return n
}

// processAll opens every file and defers the close inside the loop.
func processAll(paths []string) error {
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close() // want: defer-in-loop
	}
	return nil
}

// fanOut waits for every worker.
func fanOut(ctx context.Context, items []string) {
	var wg sync.WaitGroup
	for _, it := range items {
		wg.Add(1)
		go func(s string) {
			defer wg.Done()
			log.Println(ctx.Err(), s)
		}(it)
	}
	wg.Wait()
}
