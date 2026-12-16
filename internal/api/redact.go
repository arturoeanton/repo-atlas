package api

import (
	"bytes"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/redact"
)

// redactResponse masks secret-shaped values (keys, tokens, password = "…")
// in responses built from analyzed repos: JSON views, Markdown and diagram
// exports. It is the safety net behind the redaction done where snippets
// are produced (inspections, people notes, AI): evidence snippets, config
// values or README excerpts of other views never carry a secret to the
// browser. Streams (the agent's SSE), PDF and the HTML report (masked on
// its model) are left alone.
func redactResponse(c fiber.Ctx) error {
	if err := c.Next(); err != nil {
		return err
	}
	resp := c.Response()
	if resp.IsBodyStream() {
		return nil
	}
	body := resp.Body()
	if len(body) == 0 {
		return nil
	}
	ct := string(resp.Header.ContentType())
	var out []byte
	switch {
	case strings.HasPrefix(ct, fiber.MIMEApplicationJSON):
		out = redact.JSON(body)
	case strings.HasPrefix(ct, "text/markdown"), strings.HasPrefix(ct, "text/plain"), strings.HasPrefix(ct, "image/svg+xml"):
		out = []byte(redact.Block(string(body)))
	default:
		return nil
	}
	if !bytes.Equal(out, body) {
		resp.SetBody(out)
	}
	return nil
}
