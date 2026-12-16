package api_test

import (
	"time"

	"github.com/gofiber/fiber/v3"
)

func fiberTestConfig() fiber.TestConfig { return fiber.TestConfig{Timeout: 30 * time.Second} }
