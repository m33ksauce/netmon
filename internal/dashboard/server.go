package dashboard

import (
	"encoding/json"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/chris/netmon/internal/proto"
	"github.com/chris/netmon/internal/store"
	"github.com/nats-io/nats.go"
)

type Server struct {
	nc      *nats.Conn
	sub     *nats.Subscription
	store   *store.Store
	sse     *SSEBroker
	metrics *metrics
	tmpl    map[string]*template.Template
	http    *http.Server
	done    chan struct{}
}

func New(natsURL, listenAddr, dbPath string) (*Server, error) {
	nc, err := nats.Connect(natsURL,
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2*time.Second),
	)
	if err != nil {
		return nil, err
	}

	st, err := store.New(dbPath)
	if err != nil {
		nc.Close()
		return nil, err
	}

	s := &Server{
		nc:      nc,
		store:   st,
		sse:     NewSSEBroker(),
		metrics: newMetrics(),
		done:    make(chan struct{}),
	}

	sub, err := nc.Subscribe("probe.>", func(msg *nats.Msg) {
		s.handleMessage(msg)
	})
	if err != nil {
		st.Close()
		nc.Close()
		return nil, err
	}
	s.sub = sub

	s.initTemplates()

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/probe/", s.handleProbeDetail)
	mux.HandleFunc("/events", s.sse.ServeHTTP)
	mux.HandleFunc("/api/probes", s.handleAPIProbes)
	mux.HandleFunc("/api/probe/history", s.handleAPIProbeHistory)
	mux.HandleFunc("/partials/index-rows", s.handleIndexRows)
	mux.HandleFunc("/partials/probe-current", s.handleProbeCurrent)
	mux.HandleFunc("/partials/probe-history", s.handleProbeHistory)
	staticSub, _ := fs.Sub(staticFiles, "static")
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
	mux.Handle("/metrics", s.metrics.handler())

	s.http = &http.Server{Addr: listenAddr, Handler: mux}
	go func() {
		log.Printf("Dashboard listening on %s", listenAddr)
		if err := s.http.ListenAndServe(); err != http.ErrServerClosed {
			log.Printf("HTTP server error: %v", err)
		}
	}()

	// Start hourly prune goroutine
	go s.pruneLoop()

	return s, nil
}

func (s *Server) handleMessage(msg *nats.Msg) {
	var hb proto.Heartbeat
	if err := json.Unmarshal(msg.Data, &hb); err != nil {
		log.Printf("Bad message on %s: %v", msg.Subject, err)
		return
	}

	receivedAt := time.Now()
	if _, err := s.store.InsertHeartbeat(hb, receivedAt); err != nil {
		log.Printf("Failed to store heartbeat from %s: %v", hb.ProbeID, err)
	}

	s.metrics.update(hb.ProbeID, hb, receivedAt)

	// Broadcast SSE events for htmx
	data, _ := json.Marshal(hb)
	s.sse.Broadcast("heartbeat", string(data))
	s.sse.Broadcast("heartbeat:"+hb.ProbeID, string(data))
}

func (s *Server) pruneLoop() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			deleted, err := s.store.Prune(7 * 24 * time.Hour)
			if err != nil {
				log.Printf("Prune error: %v", err)
			} else if deleted > 0 {
				log.Printf("Pruned %d old heartbeats", deleted)
			}
		case <-s.done:
			return
		}
	}
}

func (s *Server) Close() {
	close(s.done)
	if s.sub != nil {
		s.sub.Unsubscribe()
	}
	if s.nc != nil {
		s.nc.Close()
	}
	if s.http != nil {
		s.http.Close()
	}
	if s.store != nil {
		s.store.Close()
	}
}
