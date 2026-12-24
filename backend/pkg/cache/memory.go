package cache

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"
)

type entryKind uint8

const (
	kindString entryKind = iota + 1
	kindHash
	kindSet
)

type memEntry struct {
	kind      entryKind
	str       string
	hash      map[string]string
	set       map[string]struct{}
	expiresAt time.Time // zero means no expiry
}

func (e *memEntry) expired(now time.Time) bool {
	return !e.expiresAt.IsZero() && !now.Before(e.expiresAt)
}

type memSub struct {
	store    *MemoryStore
	channels []string
	ch       chan Message
	once     sync.Once
	closed   bool
	mu       sync.Mutex
}

func (s *memSub) Channel() <-chan Message {
	return s.ch
}

func (s *memSub) Close() error {
	s.once.Do(func() {
		s.store.removeSub(s)
		s.mu.Lock()
		s.closed = true
		close(s.ch)
		s.mu.Unlock()
	})
	return nil
}

func (s *memSub) deliver(msg Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- msg:
	default:
		// Drop if subscriber buffer is full to avoid blocking publishers.
	}
}

// MemoryStore is a zero-dependency, thread-safe in-memory implementation of Store
// supporting TTL eviction, hashes, sets, and channel Pub/Sub.
type MemoryStore struct {
	mu      sync.RWMutex
	entries map[string]*memEntry
	prefix  string

	subMu sync.RWMutex
	subs  map[string]map[*memSub]struct{}

	stopCh   chan struct{}
	stopOnce sync.Once
	nowFn    func() time.Time
}

// NewMemoryStore creates a MemoryStore with background expired-key cleanup.
func NewMemoryStore(prefix string) *MemoryStore {
	return newMemoryStoreWithInterval(prefix, 30*time.Second)
}

func newMemoryStoreWithInterval(prefix string, sweepInterval time.Duration) *MemoryStore {
	m := &MemoryStore{
		entries: make(map[string]*memEntry),
		prefix:  prefix,
		subs:    make(map[string]map[*memSub]struct{}),
		stopCh:  make(chan struct{}),
		nowFn:   time.Now,
	}
	if sweepInterval > 0 {
		go m.sweepLoop(sweepInterval)
	}
	return m
}

func (m *MemoryStore) k(key string) string {
	return m.prefix + key
}

func (m *MemoryStore) now() time.Time {
	return m.nowFn()
}

func (m *MemoryStore) sweepLoop(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.evictExpired()
		case <-m.stopCh:
			return
		}
	}
}

func (m *MemoryStore) evictExpired() {
	now := m.now()
	m.mu.Lock()
	for k, e := range m.entries {
		if e.expired(now) {
			delete(m.entries, k)
		}
	}
	m.mu.Unlock()
}

func (m *MemoryStore) getEntryLocked(key string, now time.Time) (*memEntry, bool) {
	e, ok := m.entries[key]
	if !ok {
		return nil, false
	}
	if e.expired(now) {
		delete(m.entries, key)
		return nil, false
	}
	return e, true
}

func (m *MemoryStore) Get(_ context.Context, key string) (string, bool, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.RLock()
	e, ok := m.entries[fk]
	if !ok {
		m.mu.RUnlock()
		return "", false, nil
	}
	if e.expired(now) {
		m.mu.RUnlock()
		m.mu.Lock()
		if cur, exists := m.entries[fk]; exists && cur.expired(now) {
			delete(m.entries, fk)
		}
		m.mu.Unlock()
		return "", false, nil
	}
	if e.kind != kindString {
		m.mu.RUnlock()
		return "", false, errors.New("cache: wrong type for key")
	}
	val := e.str
	m.mu.RUnlock()
	return val, true, nil
}

// GetDel atomically retrieves and deletes key in a single lock acquisition so
// single-use tokens can never be redeemed twice under concurrent requests.
func (m *MemoryStore) GetDel(_ context.Context, key string) (string, bool, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return "", false, nil
	}
	if e.kind != kindString {
		return "", false, errors.New("cache: wrong type for key")
	}
	val := e.str
	delete(m.entries, fk)
	return val, true, nil
}

// CompareAndDel atomically verifies a string value in constant time and deletes key only on match.
func (m *MemoryStore) CompareAndDel(_ context.Context, key, expected string) (bool, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return false, nil
	}
	if e.kind != kindString {
		return false, errors.New("cache: wrong type for key")
	}
	if len(e.str) != len(expected) || subtle.ConstantTimeCompare([]byte(e.str), []byte(expected)) != 1 {
		return false, nil
	}
	delete(m.entries, fk)
	return true, nil
}

func (m *MemoryStore) Set(_ context.Context, key string, value string, ttl time.Duration) error {
	fk := m.k(key)
	var exp time.Time
	if ttl > 0 {
		exp = m.now().Add(ttl)
	}
	m.mu.Lock()
	m.entries[fk] = &memEntry{
		kind:      kindString,
		str:       value,
		expiresAt: exp,
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) SetNX(_ context.Context, key string, value string, ttl time.Duration) (bool, error) {
	fk := m.k(key)
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, exists := m.getEntryLocked(fk, now); exists {
		return false, nil
	}
	var exp time.Time
	if ttl > 0 {
		exp = now.Add(ttl)
	}
	m.entries[fk] = &memEntry{
		kind:      kindString,
		str:       value,
		expiresAt: exp,
	}
	return true, nil
}

func (m *MemoryStore) Del(_ context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}
	m.mu.Lock()
	for _, key := range keys {
		delete(m.entries, m.k(key))
	}
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) Incr(ctx context.Context, key string) (int64, error) {
	return m.IncrBy(ctx, key, 1)
}

func (m *MemoryStore) IncrBy(_ context.Context, key string, delta int64) (int64, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		m.entries[fk] = &memEntry{
			kind: kindString,
			str:  strconv.FormatInt(delta, 10),
		}
		return delta, nil
	}
	if e.kind != kindString {
		return 0, errors.New("cache: wrong type for key")
	}
	cur, err := strconv.ParseInt(e.str, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("cache: value is not an integer: %w", err)
	}
	next := cur + delta
	e.str = strconv.FormatInt(next, 10)
	return next, nil
}

func (m *MemoryStore) Expire(_ context.Context, key string, ttl time.Duration) error {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return nil
	}
	if ttl <= 0 {
		delete(m.entries, fk)
		return nil
	}
	e.expiresAt = now.Add(ttl)
	return nil
}

func (m *MemoryStore) TTL(_ context.Context, key string) (time.Duration, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return -2 * time.Second, nil
	}
	if e.expiresAt.IsZero() {
		return -1 * time.Second, nil
	}
	rem := e.expiresAt.Sub(now)
	if rem < 0 {
		delete(m.entries, fk)
		return -2 * time.Second, nil
	}
	return rem, nil
}

func (m *MemoryStore) HSet(_ context.Context, key string, values ...any) error {
	pairs, err := parseHashPairs(values...)
	if err != nil {
		return err
	}
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		e = &memEntry{
			kind: kindHash,
			hash: make(map[string]string, len(pairs)),
		}
		m.entries[fk] = e
	} else if e.kind != kindHash {
		return errors.New("cache: wrong type for key")
	}

	for field, val := range pairs {
		e.hash[field] = val
	}
	return nil
}

func (m *MemoryStore) HGet(_ context.Context, key, field string) (string, bool, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return "", false, nil
	}
	if e.kind != kindHash {
		return "", false, errors.New("cache: wrong type for key")
	}
	val, exists := e.hash[field]
	return val, exists, nil
}

func (m *MemoryStore) HGetAll(_ context.Context, key string) (map[string]string, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return map[string]string{}, nil
	}
	if e.kind != kindHash {
		return nil, errors.New("cache: wrong type for key")
	}
	out := make(map[string]string, len(e.hash))
	for k, v := range e.hash {
		out[k] = v
	}
	return out, nil
}

func (m *MemoryStore) HDel(_ context.Context, key string, fields ...string) error {
	if len(fields) == 0 {
		return nil
	}
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return nil
	}
	if e.kind != kindHash {
		return errors.New("cache: wrong type for key")
	}
	for _, f := range fields {
		delete(e.hash, f)
	}
	if len(e.hash) == 0 {
		delete(m.entries, fk)
	}
	return nil
}

func (m *MemoryStore) HKeys(_ context.Context, key string) ([]string, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return []string{}, nil
	}
	if e.kind != kindHash {
		return nil, errors.New("cache: wrong type for key")
	}
	keys := make([]string, 0, len(e.hash))
	for k := range e.hash {
		keys = append(keys, k)
	}
	return keys, nil
}

func (m *MemoryStore) SAdd(_ context.Context, key string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		e = &memEntry{
			kind: kindSet,
			set:  make(map[string]struct{}, len(members)),
		}
		m.entries[fk] = e
	} else if e.kind != kindSet {
		return errors.New("cache: wrong type for key")
	}
	for _, member := range members {
		e.set[member] = struct{}{}
	}
	return nil
}

func (m *MemoryStore) SRem(_ context.Context, key string, members ...string) error {
	if len(members) == 0 {
		return nil
	}
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return nil
	}
	if e.kind != kindSet {
		return errors.New("cache: wrong type for key")
	}
	for _, member := range members {
		delete(e.set, member)
	}
	if len(e.set) == 0 {
		delete(m.entries, fk)
	}
	return nil
}

func (m *MemoryStore) SPop(_ context.Context, key string) (string, bool, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return "", false, nil
	}
	if e.kind != kindSet {
		return "", false, errors.New("cache: wrong type for key")
	}
	for member := range e.set {
		delete(e.set, member)
		if len(e.set) == 0 {
			delete(m.entries, fk)
		}
		return member, true, nil
	}
	return "", false, nil
}

func (m *MemoryStore) SPopN(_ context.Context, key string, count int64) ([]string, error) {
	if count <= 0 {
		return []string{}, nil
	}
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return []string{}, nil
	}
	if e.kind != kindSet {
		return nil, errors.New("cache: wrong type for key")
	}
	out := make([]string, 0, min(int(count), len(e.set)))
	for member := range e.set {
		out = append(out, member)
		delete(e.set, member)
		if int64(len(out)) >= count {
			break
		}
	}
	if len(e.set) == 0 {
		delete(m.entries, fk)
	}
	return out, nil
}

func (m *MemoryStore) SMembers(_ context.Context, key string) ([]string, error) {
	fk := m.k(key)
	now := m.now()

	m.mu.Lock()
	defer m.mu.Unlock()

	e, ok := m.getEntryLocked(fk, now)
	if !ok {
		return []string{}, nil
	}
	if e.kind != kindSet {
		return nil, errors.New("cache: wrong type for key")
	}
	out := make([]string, 0, len(e.set))
	for member := range e.set {
		out = append(out, member)
	}
	return out, nil
}

func (m *MemoryStore) Publish(_ context.Context, channel string, payload string) error {
	m.subMu.RLock()
	subscribers := m.subs[channel]
	targets := make([]*memSub, 0, len(subscribers))
	for sub := range subscribers {
		targets = append(targets, sub)
	}
	m.subMu.RUnlock()

	msg := Message{Channel: channel, Payload: payload}
	for _, sub := range targets {
		sub.deliver(msg)
	}
	return nil
}

func (m *MemoryStore) Subscribe(_ context.Context, channels ...string) (Subscription, error) {
	sub := &memSub{
		store:    m,
		channels: append([]string(nil), channels...),
		ch:       make(chan Message, 64),
	}
	m.subMu.Lock()
	for _, chName := range channels {
		if m.subs[chName] == nil {
			m.subs[chName] = make(map[*memSub]struct{})
		}
		m.subs[chName][sub] = struct{}{}
	}
	m.subMu.Unlock()
	return sub, nil
}

func (m *MemoryStore) removeSub(sub *memSub) {
	m.subMu.Lock()
	for _, chName := range sub.channels {
		if set, ok := m.subs[chName]; ok {
			delete(set, sub)
			if len(set) == 0 {
				delete(m.subs, chName)
			}
		}
	}
	m.subMu.Unlock()
}

func (m *MemoryStore) Close() error {
	m.stopOnce.Do(func() {
		close(m.stopCh)
	})
	m.subMu.Lock()
	allSubs := make([]*memSub, 0)
	seen := make(map[*memSub]struct{})
	for _, set := range m.subs {
		for sub := range set {
			if _, ok := seen[sub]; !ok {
				seen[sub] = struct{}{}
				allSubs = append(allSubs, sub)
			}
		}
	}
	m.subs = make(map[string]map[*memSub]struct{})
	m.subMu.Unlock()

	for _, sub := range allSubs {
		sub.mu.Lock()
		if !sub.closed {
			sub.closed = true
			close(sub.ch)
		}
		sub.mu.Unlock()
	}
	return nil
}

func parseHashPairs(values ...any) (map[string]string, error) {
	if len(values) == 0 {
		return map[string]string{}, nil
	}
	if len(values) == 1 {
		switch m := values[0].(type) {
		case map[string]string:
			out := make(map[string]string, len(m))
			for k, v := range m {
				out[k] = v
			}
			return out, nil
		case map[string]any:
			out := make(map[string]string, len(m))
			for k, v := range m {
				out[k] = fmt.Sprint(v)
			}
			return out, nil
		default:
			return nil, errors.New("cache: HSet requires field-value pairs or a map")
		}
	}
	if len(values)%2 != 0 {
		return nil, errors.New("cache: HSet requires an even number of field-value arguments")
	}
	out := make(map[string]string, len(values)/2)
	for i := 0; i < len(values); i += 2 {
		out[fmt.Sprint(values[i])] = fmt.Sprint(values[i+1])
	}
	return out, nil
}
