package dashboard

import (
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/chris/netmon/internal/proto"
	"github.com/nats-io/nats.go"
)

type ProbeState struct {
	LastHeartbeat proto.Heartbeat
	LastSeen      time.Time
	History       []proto.Heartbeat
}

func (ps *ProbeState) Status() string {
	age := time.Since(ps.LastSeen)
	switch {
	case age < 90*time.Second:
		return "green"
	case age < 5*time.Minute:
		return "yellow"
	default:
		return "red"
	}
}

type Server struct {
	nc     *nats.Conn
	sub    *nats.Subscription
	probes map[string]*ProbeState
	mu     sync.RWMutex
	sse    *SSEBroker
	http   *http.Server
}

func New(natsURL, listenAddr string) (*Server, error) {
	nc, err := nats.Connect(natsURL,
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		return nil, err
	}

	s := &Server{
		nc:     nc,
		probes: make(map[string]*ProbeState),
		sse:    NewSSEBroker(),
	}

	sub, err := nc.Subscribe("probe.>", func(msg *nats.Msg) {
		s.handleMessage(msg)
	})
	if err != nil {
		nc.Close()
		return nil, err
	}
	s.sub = sub

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/probe/", s.handleProbeDetail)
	mux.HandleFunc("/events", s.sse.ServeHTTP)
	mux.HandleFunc("/api/probes", s.handleAPIProbes)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticFiles))))

	s.http = &http.Server{Addr: listenAddr, Handler: mux}
	go func() {
		log.Printf("Dashboard listening on %s", listenAddr)
		if err := s.http.ListenAndServe(); err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
		}
	}()

	return s, nil
}

const maxHistory = 60

func (s *Server) handleMessage(msg *nats.Msg) {
	var hb proto.Heartbeat
	if err := json.Unmarshal(msg.Data, &hb); err != nil {
		log.Printf("Bad message on %s: %v", msg.Subject, err)
		return
	}

	s.mu.Lock()
	ps, ok := s.probes[hb.ProbeID]
	if !ok {
		ps = &ProbeState{}
		s.probes[hb.ProbeID] = ps
	}
	ps.LastHeartbeat = hb
	ps.LastSeen = time.Now()
	ps.History = append(ps.History, hb)
	if len(ps.History) > maxHistory {
		ps.History = ps.History[len(ps.History)-maxHistory:]
	}
	s.mu.Unlock()

	// Push to SSE clients
	data, _ := json.Marshal(hb)
	s.sse.Broadcast(string(data))
}

func (s *Server) getProbes() map[string]*ProbeState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	// Return a shallow copy of the map
	cp := make(map[string]*ProbeState, len(s.probes))
	for k, v := range s.probes {
		cp[k] = v
	}
	return cp
}

func (s *Server) getProbe(id string) *ProbeState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.probes[id]
}

func (s *Server) Close() {
	if s.sub != nil {
		s.sub.Unsubscribe()
	}
	if s.nc != nil {
		s.nc.Close()
	}
	if s.http != nil {
		s.http.Close()
	}
}
