package collector

import (
	"time"

	"github.com/chris/netmon/internal/proto"
	probing "github.com/prometheus-community/pro-bing"
)

func PingTarget(target string) proto.PingResult {
	pinger, err := probing.NewPinger(target)
	if err != nil {
		return proto.PingResult{Target: target, Reachable: false, Loss: 1.0}
	}

	pinger.Count = 3
	pinger.Timeout = 5 * time.Second
	pinger.SetPrivileged(false) // use UDP, no root needed

	err = pinger.Run()
	if err != nil {
		return proto.PingResult{Target: target, Reachable: false, Loss: 1.0}
	}

	stats := pinger.Statistics()
	return proto.PingResult{
		Target:    target,
		Latency:   stats.AvgRtt,
		Loss:      stats.PacketLoss / 100.0,
		Reachable: stats.PacketsRecv > 0,
	}
}

func PingTargets(targets []string) []proto.PingResult {
	results := make([]proto.PingResult, len(targets))
	for i, t := range targets {
		results[i] = PingTarget(t)
	}
	return results
}
