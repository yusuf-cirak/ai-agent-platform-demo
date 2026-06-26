// Package bus is the live fan-out backbone (Redis Streams).
// Events are XADD'd per session; viewers tail with reconnect-by-id, so one
// worker stream fans out to N WebSocket viewers across control-plane instances.
package bus

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"aapcp/internal/pb"

	"github.com/redis/go-redis/v9"
)

const maxLen = 10000 // hot window; older history lives durably in Postgres

type Broker struct{ rdb *redis.Client }

func NewBroker(addr string) *Broker {
	return &Broker{rdb: redis.NewClient(&redis.Options{Addr: addr})}
}

func (b *Broker) Close() error { return b.rdb.Close() }

func streamKey(sessionID string) string { return "session:" + sessionID + ":events" }

// Frame is what a viewer receives (payload parsed back to an object).
type Frame struct {
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Ts      float64         `json:"ts"`
}

// Publish implements runtimesvc.EventSink — called on every ingested event.
func (b *Broker) Publish(e *pb.Event) {
	payload := e.Payload
	if payload == "" {
		payload = "{}"
	}
	frame, _ := json.Marshal(Frame{Seq: e.Seq, Type: e.Type, Payload: json.RawMessage(payload), Ts: e.Ts})
	err := b.rdb.XAdd(context.Background(), &redis.XAddArgs{
		Stream: streamKey(e.SessionId),
		MaxLen: maxLen,
		Approx: true,
		Values: map[string]any{"seq": e.Seq, "frame": string(frame)},
	}).Err()
	if err != nil {
		log.Printf("redis xadd seq=%d: %v", e.Seq, err)
	}
}

// Tail does one blocking XREAD from fromID. Returns frames + the new cursor id.
// fromID "0" reads the whole retained window; a stream id reads only newer.
func (b *Broker) Tail(ctx context.Context, sessionID, fromID string, block time.Duration) ([]Frame, string, error) {
	res, err := b.rdb.XRead(ctx, &redis.XReadArgs{
		Streams: []string{streamKey(sessionID), fromID},
		Block:   block,
		Count:   256,
	}).Result()
	if err == redis.Nil {
		return nil, fromID, nil // block timeout, no new data
	}
	if err != nil {
		return nil, fromID, err
	}
	var frames []Frame
	last := fromID
	for _, stream := range res {
		for _, msg := range stream.Messages {
			last = msg.ID
			raw, ok := msg.Values["frame"].(string)
			if !ok {
				continue
			}
			var f Frame
			if json.Unmarshal([]byte(raw), &f) == nil {
				frames = append(frames, f)
			}
		}
	}
	return frames, last, nil
}
