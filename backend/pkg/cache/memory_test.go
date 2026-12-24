package cache_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"yabox/pkg/cache"
)

func TestMemoryStoreStringsTTLIncr(t *testing.T) {
	ctx := context.Background()
	store := cache.NewMemoryStore("test:")
	defer store.Close()

	if err := store.Set(ctx, "k1", "v1", 60*time.Millisecond); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	got, ok, err := store.Get(ctx, "k1")
	if err != nil || !ok || got != "v1" {
		t.Fatalf("Get(k1) = (%q, %v, %v), want (v1, true, nil)", got, ok, err)
	}

	// SetNX should fail while key exists.
	set, err := store.SetNX(ctx, "k1", "v2", time.Second)
	if err != nil || set {
		t.Fatalf("SetNX on existing key = (%v, %v), want (false, nil)", set, err)
	}

	// Wait for TTL expiry.
	time.Sleep(85 * time.Millisecond)
	if _, ok, err := store.Get(ctx, "k1"); err != nil || ok {
		t.Fatalf("expected k1 to expire, got ok=%v err=%v", ok, err)
	}

	// SetNX should succeed after expiry.
	set, err = store.SetNX(ctx, "k1", "v2", time.Second)
	if err != nil || !set {
		t.Fatalf("SetNX after expiry = (%v, %v), want (true, nil)", set, err)
	}

	// Incr & Expire
	n1, err := store.Incr(ctx, "counter")
	if err != nil || n1 != 1 {
		t.Fatalf("Incr #1 = (%d, %v), want (1, nil)", n1, err)
	}
	n2, err := store.IncrBy(ctx, "counter", 4)
	if err != nil || n2 != 5 {
		t.Fatalf("IncrBy(4) = (%d, %v), want (5, nil)", n2, err)
	}
	if err := store.Expire(ctx, "counter", 50*time.Millisecond); err != nil {
		t.Fatalf("Expire failed: %v", err)
	}
	ttl, err := store.TTL(ctx, "counter")
	if err != nil || ttl <= 0 {
		t.Fatalf("expected positive TTL, got %v (err=%v)", ttl, err)
	}
	time.Sleep(70 * time.Millisecond)
	if _, ok, _ := store.Get(ctx, "counter"); ok {
		t.Fatal("expected counter to expire after Expire()")
	}
}

func TestMemoryStoreHashSetAndPubSub(t *testing.T) {
	ctx := context.Background()
	store := cache.NewMemoryStore("yb:")
	defer store.Close()

	// Hash ops (both pair syntax and map syntax)
	if err := store.HSet(ctx, "user_devices:1", "1:1.2.3.4", "1700000000", "2:5.6.7.8", "1700000001"); err != nil {
		t.Fatalf("HSet pairs failed: %v", err)
	}
	if err := store.HSet(ctx, "user_devices:1", map[string]string{"3:9.9.9.9": "1700000002"}); err != nil {
		t.Fatalf("HSet map failed: %v", err)
	}
	all, err := store.HGetAll(ctx, "user_devices:1")
	if err != nil || len(all) != 3 {
		t.Fatalf("HGetAll len = %d (err=%v), want 3", len(all), err)
	}
	keys, err := store.HKeys(ctx, "user_devices:1")
	if err != nil || len(keys) != 3 {
		t.Fatalf("HKeys len = %d (err=%v), want 3", len(keys), err)
	}
	if err := store.HDel(ctx, "user_devices:1", "2:5.6.7.8"); err != nil {
		t.Fatalf("HDel failed: %v", err)
	}
	if _, ok, _ := store.HGet(ctx, "user_devices:1", "2:5.6.7.8"); ok {
		t.Fatal("expected deleted hash field to be absent")
	}

	// Set ops
	if err := store.SAdd(ctx, "pending", "10", "20", "10", "30"); err != nil {
		t.Fatalf("SAdd failed: %v", err)
	}
	members, err := store.SMembers(ctx, "pending")
	if err != nil || len(members) != 3 {
		t.Fatalf("SMembers = %v (err=%v), want 3 unique items", members, err)
	}
	sort.Strings(members)
	popped, ok, err := store.SPop(ctx, "pending")
	if err != nil || !ok || popped == "" {
		t.Fatalf("SPop = (%q, %v, %v), want item", popped, ok, err)
	}
	rem, err := store.SPopN(ctx, "pending", 5)
	if err != nil || len(rem) != 2 {
		t.Fatalf("SPopN = %v (err=%v), want 2 remaining", rem, err)
	}
	if _, ok, _ := store.SPop(ctx, "pending"); ok {
		t.Fatal("expected empty set after draining")
	}

	// PubSub ops
	sub1, err := store.Subscribe(ctx, "node:push")
	if err != nil {
		t.Fatalf("Subscribe sub1 failed: %v", err)
	}
	defer sub1.Close()

	sub2, err := store.Subscribe(ctx, "node:push")
	if err != nil {
		t.Fatalf("Subscribe sub2 failed: %v", err)
	}
	defer sub2.Close()

	if err := store.Publish(ctx, "node:push", `{"event":"sync.config","node_id":5}`); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}

	for i, s := range []cache.Subscription{sub1, sub2} {
		select {
		case msg := <-s.Channel():
			if msg.Channel != "node:push" || msg.Payload != `{"event":"sync.config","node_id":5}` {
				t.Fatalf("sub%d unexpected msg: %+v", i+1, msg)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub%d timed out waiting for pubsub message", i+1)
		}
	}
}
