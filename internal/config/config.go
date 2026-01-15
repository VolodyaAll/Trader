// Package config provides configuration management for the application.
package config

import (
	"errors"
	"fmt"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	HTTP struct {
		Addr string `yaml:"addr"`
	} `yaml:"http"`

	Dzengi struct {
		RestBaseURL    string `yaml:"rest_base_url"`
		PollIntervalMS int    `yaml:"poll_interval_ms"`
		RecvWindowMS   int    `yaml:"recv_window_ms"`
		APIKey         string `yaml:"api_key"`
		APISecret      string `yaml:"api_secret"`
	} `yaml:"dzengi"`

	Arb struct {
		MinProfitBps     int     `yaml:"min_profit_bps"`
		SlippageBps      int     `yaml:"slippage_bps"`
		TakerFeeBps      int     `yaml:"taker_fee_bps"`
		StartAmount      float64 `yaml:"start_amount"`
		UseLeveragePairs *bool   `yaml:"use_leverage_pairs"`
	} `yaml:"arb"`

	Storage struct {
		PostgresDSN string `yaml:"postgres_dsn"`
	} `yaml:"storage"`
}

//nolint:gocritic
func (c Config) UseLeveragePairs() bool {
	if c.Arb.UseLeveragePairs == nil {
		return true
	}

	return *c.Arb.UseLeveragePairs
}

//nolint:gocritic
func (c Config) DzengiPollInterval() time.Duration {
	if c.Dzengi.PollIntervalMS <= 0 {
		return 500 * time.Millisecond
	}

	return time.Duration(c.Dzengi.PollIntervalMS) * time.Millisecond
}

func Load(path string) (Config, error) {
	if info, err := os.Stat(path); err != nil {
		return Config{}, err
	} else if !info.Mode().IsRegular() {
		return Config{}, fmt.Errorf("config file must be a regular file")
	}
	b, err := os.ReadFile(path) // #nosec G304 -- path is validated above to be a regular file
	if err != nil {
		return Config{}, err
	}

	var cfg Config
	if err := yaml.Unmarshal(b, &cfg); err != nil {
		return Config{}, err
	}

	if cfg.HTTP.Addr == "" {
		cfg.HTTP.Addr = ":8080"
	}
	if cfg.Dzengi.RestBaseURL == "" {
		return Config{}, errors.New("dzengi.rest_base_url is required")
	}
	if cfg.Storage.PostgresDSN == "" {
		return Config{}, errors.New("storage.postgres_dsn is required")
	}
	if cfg.Arb.StartAmount <= 0 {
		cfg.Arb.StartAmount = 100
	}

	return cfg, nil
}
