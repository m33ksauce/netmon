package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/chris/netmon/internal/collector"
	"github.com/chris/netmon/internal/proto"
	"github.com/chris/netmon/internal/publish"
	"gopkg.in/yaml.v3"
)

type Config struct {
	ProbeID              string        `yaml:"probe_id"`
	NatsURL              string        `yaml:"nats_url"`
	HeartbeatInterval    time.Duration `yaml:"heartbeat_interval"`
	PingTargets          []string      `yaml:"ping_targets"`
	PublicIPCheckInterval time.Duration `yaml:"public_ip_check_interval"`
	QueuePath            string        `yaml:"queue_path"`
}

func defaultConfig() Config {
	hostname, _ := os.Hostname()
	cacheDir, _ := os.UserCacheDir()
	if cacheDir == "" {
		cacheDir = "/tmp"
	}
	return Config{
		ProbeID:              hostname,
		NatsURL:              "nats://localhost:4222",
		HeartbeatInterval:    60 * time.Second,
		PingTargets:          []string{"1.1.1.1", "8.8.8.8"},
		PublicIPCheckInterval: 5 * time.Minute,
		QueuePath:            filepath.Join(cacheDir, "netmon", "queue.db"),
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

	log.Printf("Starting probe %q, NATS: %s, interval: %s", cfg.ProbeID, cfg.NatsURL, cfg.HeartbeatInterval)

	// Ensure queue directory exists
	if err := os.MkdirAll(filepath.Dir(cfg.QueuePath), 0755); err != nil {
		log.Fatalf("Failed to create queue dir: %v", err)
	}

	queue, err := publish.NewQueue(cfg.QueuePath)
	if err != nil {
		log.Fatalf("Failed to open queue: %v", err)
	}
	defer queue.Close()

	pub, err := publish.NewPublisher(cfg.NatsURL, queue)
	if err != nil {
		log.Fatalf("Failed to connect to NATS: %v", err)
	}
	defer pub.Close()

	ipCollector := collector.NewIPCollector(cfg.PublicIPCheckInterval)

	ticker := time.NewTicker(cfg.HeartbeatInterval)
	defer ticker.Stop()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	// Send first heartbeat immediately
	sendHeartbeat(cfg, pub, ipCollector)

	for {
		select {
		case <-ticker.C:
			sendHeartbeat(cfg, pub, ipCollector)
		case sig := <-sigCh:
			log.Printf("Received %v, shutting down", sig)
			return
		}
	}
}

func sendHeartbeat(cfg Config, pub *publish.Publisher, ipCollector *collector.IPCollector) {
	ipInfo, _ := ipCollector.Collect()
	pingResults := collector.PingTargets(cfg.PingTargets)

	hb := proto.Heartbeat{
		ProbeID:     cfg.ProbeID,
		Timestamp:   time.Now().UTC(),
		Uptime:      collector.GetUptime(),
		LocalIPs:    ipInfo.LocalIPs,
		PublicIP:    ipInfo.PublicIP,
		Gateway:     ipInfo.Gateway,
		PingResults: pingResults,
	}

	subject := fmt.Sprintf("probe.%s.heartbeat", cfg.ProbeID)
	if err := pub.Publish(subject, hb); err != nil {
		log.Printf("Publish error: %v", err)
	} else {
		log.Printf("Heartbeat sent (connected=%v, queued=%d)", pub.IsConnected(), 0)
	}
}
