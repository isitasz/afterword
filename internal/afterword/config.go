package afterword

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
)

type Config struct {
	Port             string
	Environment      string
	DatabaseURL      string
	AdminUsername    string
	AdminPassword    string
	EncryptionKey    string
	VercelDeployHook string
	ExternalAPIKeys  map[string]string
}

func LoadConfig() (Config, error) {
	var file struct {
		Admin struct {
			Username string
			Password string
		}
		ExternalApis             map[string]string
		AppSettingsEncryptionKey string
	}
	if b, err := os.ReadFile("configuration.json"); err == nil {
		if err := json.Unmarshal(b, &file); err != nil {
			return Config{}, errors.New("configuration.json is invalid JSON")
		}
	}
	get := func(names ...string) string {
		for _, name := range names {
			if value := strings.TrimSpace(os.Getenv(name)); value != "" {
				return value
			}
		}
		return ""
	}
	cfg := Config{
		Port:             get("PORT"),
		Environment:      get("ASPNETCORE_ENVIRONMENT", "APP_ENV"),
		DatabaseURL:      get("NEON_CONNECTION_STRING"),
		AdminUsername:    get("Admin__Username"),
		AdminPassword:    get("Admin__Password"),
		EncryptionKey:    get("APP_SETTINGS_ENCRYPTION_KEY"),
		VercelDeployHook: get("VERCEL_DEPLOY_HOOK"),
		ExternalAPIKeys:  file.ExternalApis,
	}
	if cfg.Port == "" {
		cfg.Port = "10000"
	}
	if cfg.Environment == "" {
		cfg.Environment = "Production"
	}
	if cfg.AdminUsername == "" {
		cfg.AdminUsername = file.Admin.Username
	}
	if cfg.AdminPassword == "" {
		cfg.AdminPassword = file.Admin.Password
	}
	if cfg.EncryptionKey == "" {
		cfg.EncryptionKey = file.AppSettingsEncryptionKey
	}
	if cfg.DatabaseURL == "" {
		return Config{}, errors.New("NEON_CONNECTION_STRING is required")
	}
	return cfg, nil
}
