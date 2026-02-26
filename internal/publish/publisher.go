package publish

import (
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
)

type Publisher struct {
	nc       *nats.Conn
	js       nats.JetStreamContext
	queue    *Queue
	mu       sync.RWMutex
	connected bool
}

func NewPublisher(natsURL string, queue *Queue) (*Publisher, error) {
	p := &Publisher{queue: queue}

	opts := []nats.Option{
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
		nats.DisconnectErrHandler(func(_ *nats.Conn, err error) {
			log.Printf("NATS disconnected: %v", err)
			p.mu.Lock()
			p.connected = false
			p.mu.Unlock()
		}),
		nats.ReconnectHandler(func(_ *nats.Conn) {
			log.Println("NATS reconnected")
			p.mu.Lock()
			p.connected = true
			p.mu.Unlock()
			go p.drainQueue()
		}),
		nats.ConnectHandler(func(_ *nats.Conn) {
			log.Println("NATS connected")
			p.mu.Lock()
			p.connected = true
			p.mu.Unlock()
			go p.drainQueue()
		}),
	}

	nc, err := nats.Connect(natsURL, opts...)
	if err != nil {
		return nil, fmt.Errorf("nats connect: %w", err)
	}

	js, err := nc.JetStream()
	if err != nil {
		nc.Close()
		return nil, fmt.Errorf("jetstream: %w", err)
	}

	p.nc = nc
	p.js = js
	return p, nil
}

func (p *Publisher) IsConnected() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.connected
}

func (p *Publisher) Publish(subject string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	if !p.IsConnected() {
		return p.queue.Enqueue(subject, payload)
	}

	_, err = p.js.Publish(subject, payload)
	if err != nil {
		log.Printf("JetStream publish failed, queuing: %v", err)
		return p.queue.Enqueue(subject, payload)
	}
	return nil
}

func (p *Publisher) drainQueue() {
	entries, err := p.queue.PeekAll()
	if err != nil {
		log.Printf("queue peek error: %v", err)
		return
	}
	if len(entries) == 0 {
		return
	}

	log.Printf("Draining %d queued messages", len(entries))
	for _, entry := range entries {
		if !p.IsConnected() {
			log.Println("Lost connection during drain, stopping")
			return
		}
		_, err := p.js.Publish(entry.Subject, entry.Payload)
		if err != nil {
			log.Printf("Drain publish failed, stopping: %v", err)
			return
		}
		if err := p.queue.Delete(entry.Key); err != nil {
			log.Printf("Queue delete error: %v", err)
		}
	}
	log.Println("Queue drained successfully")
}

func (p *Publisher) Close() {
	if p.nc != nil {
		p.nc.Drain()
	}
}
