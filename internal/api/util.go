package api

import (
	"encoding/json"
	"net/url"

	"github.com/gofiber/fiber/v3"
)

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

// param returns a path parameter URL-decoded (ids may contain ':' → %3A).
func param(c fiber.Ctx, name string) string {
	v := c.Params(name)
	if d, err := url.PathUnescape(v); err == nil {
		return d
	}
	return v
}
