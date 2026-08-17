// Package config holds runtime configuration for the patrol server.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config is the resolved configuration loaded from environment variables.
type Config struct {
	HTTPAddr            string
	EscalationInterval  time.Duration
	CacheReplayInterval time.Duration
	InventoryInterval   time.Duration
	// RollbackTimeout is how long an equipment issue may stay in the
	// Locked state without confirmation before the background job rolls
	// it back, modelling a client that disconnected mid-submission.
	RollbackTimeout time.Duration
}

// Default returns a configuration with sensible production defaults.
func Default() Config {
	return Config{
		HTTPAddr:            ":54245",
		EscalationInterval:  30 * time.Second,
		CacheReplayInterval: 15 * time.Second,
		InventoryInterval:   60 * time.Second,
		RollbackTimeout:     2 * time.Minute,
	}
}

// FromEnv overlays environment variables on top of the default configuration.
func FromEnv() Config {
	c := Default()
	if v := os.Getenv("PATROL_HTTP_ADDR"); v != "" {
		c.HTTPAddr = v
	}
	if v := os.Getenv("PATROL_ESCALATION_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.EscalationInterval = d
		}
	}
	if v := os.Getenv("PATROL_ROLLBACK_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.RollbackTimeout = d
		}
	}
	return c
}

// Validate checks the configuration for obvious mistakes.
func (c Config) Validate() error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("http addr must not be empty")
	}
	if c.EscalationInterval <= 0 {
		return fmt.Errorf("escalation interval must be positive")
	}
	if c.RollbackTimeout <= 0 {
		return fmt.Errorf("rollback timeout must be positive")
	}
	return nil
}

// Port returns the numeric port parsed from HTTPAddr.
func (c Config) Port() int {
	s := c.HTTPAddr
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			p, err := strconv.Atoi(s[i+1:])
			if err == nil {
				return p
			}
			return 54245
		}
	}
	return 54245
}
