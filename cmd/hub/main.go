package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/chris/netmon/internal/dashboard"
	"gopkg.in/yaml.v3"
)

type Config struct {
	NatsURL    string `yaml:"nats_url"`
	ListenAddr string `yaml:"listen_addr"`
	DBPath     string `yaml:"db_path"`
}

func defaultConfig() Config {
	return Config{
		NatsURL:    "nats://localhost:4222",
		ListenAddr: ":8080",
		DBPath:     "netmon.db",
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
	port := flag.Int("port", 0, "dashboard listen port (overrides config)")
	natsFlag := flag.String("nats", "", "NATS server URL (overrides config and NATS_URL env)")
	dbFlag := flag.String("db", "", "SQLite database path (overrides config and DB_PATH env)")
	flag.Parse()

	cfg, err := loadConfig(*configPath)
	if err != nil && *configPath != "" {
		log.Fatalf("Failed to load config: %v", err)
	}

	if *port != 0 {
		cfg.ListenAddr = fmt.Sprintf(":%d", *port)
	}

	// NATS URL precedence: --nats flag > NATS_URL env > config file > default
	if *natsFlag != "" {
		cfg.NatsURL = *natsFlag
	} else if envURL := os.Getenv("NATS_URL"); envURL != "" {
		cfg.NatsURL = envURL
	}

	// DB path precedence: --db flag > DB_PATH env > config file > default
	if *dbFlag != "" {
		cfg.DBPath = *dbFlag
	} else if envDB := os.Getenv("DB_PATH"); envDB != "" {
		cfg.DBPath = envDB
	}

	log.Printf("Starting hub, NATS: %s, listen: %s, db: %s", cfg.NatsURL, cfg.ListenAddr, cfg.DBPath)

	srv, err := dashboard.New(cfg.NatsURL, cfg.ListenAddr, cfg.DBPath)
	if err != nil {
		log.Fatalf("Failed to start dashboard: %v", err)
	}
	defer srv.Close()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	log.Println("Shutting down")
}
