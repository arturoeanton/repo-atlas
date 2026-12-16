package common

import "time"

// Deprecated: Retry reintenta fn hasta n veces sin backoff; usar un backoff exponencial.
func Retry(n int, fn func() error) error {
	var err error
	for i := 0; i < n; i++ {
		if err = fn(); err == nil {
			return nil
		}
		time.Sleep(time.Duration(i) * 100 * time.Millisecond)
	}
	return err
}
