package collector

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

type IPInfo struct {
	LocalIPs []string
	PublicIP string
	Gateway  string
}

type IPCollector struct {
	mu              sync.RWMutex
	cachedPublicIP  string
	publicIPExpiry  time.Time
	publicIPRefresh time.Duration
}

func NewIPCollector(publicIPRefresh time.Duration) *IPCollector {
	return &IPCollector{publicIPRefresh: publicIPRefresh}
}

func (c *IPCollector) Collect() (IPInfo, error) {
	info := IPInfo{}

	info.LocalIPs = getLocalIPs()
	info.Gateway = getDefaultGateway()

	c.mu.RLock()
	if time.Now().Before(c.publicIPExpiry) {
		info.PublicIP = c.cachedPublicIP
		c.mu.RUnlock()
		return info, nil
	}
	c.mu.RUnlock()

	pubIP, err := getPublicIP()
	if err == nil {
		c.mu.Lock()
		c.cachedPublicIP = pubIP
		c.publicIPExpiry = time.Now().Add(c.publicIPRefresh)
		c.mu.Unlock()
		info.PublicIP = pubIP
	} else {
		c.mu.RLock()
		info.PublicIP = c.cachedPublicIP // use stale value
		c.mu.RUnlock()
	}

	return info, nil
}

func getLocalIPs() []string {
	var ips []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			if ipnet, ok := addr.(*net.IPNet); ok && !ipnet.IP.IsLoopback() {
				ips = append(ips, ipnet.IP.String())
			}
		}
	}
	return ips
}

func getPublicIP() (string, error) {
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://api.ipify.org")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(body)), nil
}

func getDefaultGateway() string {
	switch runtime.GOOS {
	case "linux":
		return getGatewayLinux()
	case "darwin":
		return getGatewayDarwin()
	default:
		return ""
	}
}

func getGatewayLinux() string {
	out, err := exec.Command("ip", "route", "show", "default").Output()
	if err != nil {
		return ""
	}
	// "default via 192.168.1.1 dev eth0 ..."
	fields := strings.Fields(string(out))
	for i, f := range fields {
		if f == "via" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return ""
}

func getGatewayDarwin() string {
	out, err := exec.Command("netstat", "-rn").Output()
	if err != nil {
		return ""
	}
	scanner := bufio.NewScanner(strings.NewReader(string(out)))
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "default" {
			gw := fields[1]
			if ip := net.ParseIP(gw); ip != nil && ip.To4() != nil {
				return gw
			}
		}
	}
	return fmt.Sprintf("parse error")
}
