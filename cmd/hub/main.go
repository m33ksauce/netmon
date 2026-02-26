package main

import (
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/chris/netmon/internal/dashboard"
	"gopkg.in/yaml.v3"
)

type Config struct {
	NatsURL  string `yaml:"nats_url"`
	ListenAddr string `yaml:"listen_addr"`
}

func defaultConfig() Config {
	return Config{
		NatsURL:    "nats://localhost:4222",
		ListenAddr: ":8080",
	}
}

func loadConfig(path string) (Config, error) {
	cfg := defaultConfig()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func main() {
	configPath := flag.String("config", "", "path to config file")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil && *configPath != "" {
		log.Fatalf("Failed to load config: %v", err)
	}

	log.Printf("Starting hub, NATS: %s, listen: %s", cfg.NatsURL, cfg.ListenAddr)

	srv, err := dashboard.New(cfg.NatsURL, cfg.ListenAddr)
	if err != nil {
		log.Fatalf("Failed to start dashboard: %v", err)
	}
	defer srv.Close()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("Shutting down")
}
