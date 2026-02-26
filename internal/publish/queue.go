package publish

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sync/atomic"

	bolt "go.etcd.io/bbolt"
)

var bucketName = []byte("queue")

type QueueEntry struct {
	Key     uint64 `json:"-"`
	Subject string `json:"subject"`
	Payload []byte `json:"payload"`
}

type Queue struct {
	db  *bolt.DB
	seq atomic.Uint64
}

func NewQueue(path string) (*Queue, error) {
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		return nil, fmt.Errorf("open bbolt: %w", err)
	}

	q := &Queue{db: db}

	// Initialize bucket and load last sequence number
	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists(bucketName)
		if err != nil {
			return err
		}
		c := b.Cursor()
		k, _ := c.Last()
		if k != nil {
			q.seq.Store(binary.BigEndian.Uint64(k))
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("init bucket: %w", err)
	}

	return q, nil
}

func (q *Queue) Enqueue(subject string, payload []byte) error {
	entry := QueueEntry{Subject: subject, Payload: payload}
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("marshal queue entry: %w", err)
	}

	seq := q.seq.Add(1)
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, seq)

	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketName).Put(key, data)
	})
}

func (q *Queue) PeekAll() ([]QueueEntry, error) {
	var entries []QueueEntry
	err := q.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketName)
		return b.ForEach(func(k, v []byte) error {
			var entry QueueEntry
			if err := json.Unmarshal(v, &entry); err != nil {
				return err
			}
			entry.Key = binary.BigEndian.Uint64(k)
			entries = append(entries, entry)
			return nil
		})
	})
	return entries, err
}

func (q *Queue) Delete(seq uint64) error {
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, seq)
	return q.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketName).Delete(key)
	})
}

func (q *Queue) Len() int {
	count := 0
	q.db.View(func(tx *bolt.Tx) error {
		count = tx.Bucket(bucketName).Stats().KeyN
		return nil
	})
	return count
}

func (q *Queue) Close() error {
	return q.db.Close()
}
