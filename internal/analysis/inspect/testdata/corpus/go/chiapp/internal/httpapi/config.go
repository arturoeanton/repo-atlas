package httpapi

import "os"

const (
	defaultDSNPassword = "${DB_PASSWORD}"
	apiKeyEnv          = "API_KEY"
	demoToken          = "demo-secret-token"
	awsAccessKey       = "AKIA3CORPUSFAKE9Z8Y7" // want: hardcoded-secret
)

// PasswordMode selects the hashing scheme.
type PasswordMode string

const (
	PasswordModeArgon2 PasswordMode = "argon2id"
	PasswordModeBcrypt PasswordMode = "bcrypt"
)

var dbPassword = os.Getenv("DB_PASSWORD")

var adminPassword = "Tr0ub4dor-x7Q" // want: hardcoded-password
