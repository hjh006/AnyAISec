package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	bolt "go.etcd.io/bbolt"
)

var journalError = errors.New("重试队列不可用，请核对目录权限、来源凭据和容量")
var queueBucket = []byte("ai-results/v1")
var bindingKey = []byte("binding")

type journal struct {
	db     *bolt.DB
	cipher cipher.AEAD
}

func openJournal(path, origin, token string) (*journal, error) {
	dir, err := os.Lstat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 {
		return nil, journalError
	}
	f, err := os.Lstat(path)
	if err == nil && (!f.Mode().IsRegular() || f.Mode().Perm() != 0600) || err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, journalError
	}
	key := hmac.New(sha256.New, []byte(token))
	key.Write([]byte("scarlet:ai:queue:v1\x00" + origin))
	block, err := aes.NewCipher(key.Sum(nil))
	if err != nil {
		return nil, journalError
	}
	gcm, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, journalError
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: time.Second})
	if err != nil {
		return nil, journalError
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b, e := tx.CreateBucketIfNotExists(queueBucket)
		if e != nil {
			return e
		}
		if state := b.Get(bindingKey); state != nil {
			if _, e = gcm.Open(nil, nil, state, bindingKey); e != nil {
				return journalError
			}
			return nil
		}
		return b.Put(bindingKey, gcm.Seal(nil, nil, nil, bindingKey))
	})
	if err != nil {
		db.Close()
		return nil, journalError
	}
	return &journal{db, gcm}, nil
}
func (j *journal) any() bool {
	pending := true
	_ = j.db.View(func(tx *bolt.Tx) error { pending = tx.Bucket(queueBucket).Stats().KeyN > 1; return nil })
	return pending
}
func (j *journal) put(b aiobserve.Batch) error {
	raw, err := json.Marshal(b)
	if err != nil || !b.Valid() || len(raw) > aiobserve.MaxResultBytes {
		return journalError
	}
	key := []byte(b.Digest())
	return j.db.Update(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(queueBucket)
		if bucket.Get(key) != nil {
			return nil
		}
		if bucket.Stats().KeyN > 64 {
			return journalError
		}
		value := append(binary.BigEndian.AppendUint64(nil, uint64(time.Now().Unix())), raw...)
		return bucket.Put(key, j.cipher.Seal(nil, nil, value, key))
	})
}

type pendingResult struct {
	key     []byte
	created time.Time
	b       aiobserve.Batch
}

func (j *journal) read() ([]pendingResult, error) {
	var results []pendingResult
	err := j.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(queueBucket).ForEach(func(k, v []byte) error {
			if string(k) == string(bindingKey) {
				return nil
			}
			raw, e := j.cipher.Open(nil, nil, v, k)
			var b aiobserve.Batch
			if e != nil || len(raw) < 9 || json.Unmarshal(raw[8:], &b) != nil || !b.Valid() || b.Digest() != string(k) {
				return journalError
			}
			results = append(results, pendingResult{append([]byte(nil), k...), time.Unix(int64(binary.BigEndian.Uint64(raw)), 0), b})
			return nil
		})
	})
	return results, err
}
func (o *observer) drain(ctx context.Context) error {
	if !o.pending.any() {
		return nil
	}
	items, err := o.pending.read()
	if err != nil {
		return err
	}
	// A revoked or changed credential can neither redirect nor replay a batch.
	// One permanent rejection must not starve unrelated batches.
	ready := o.preflight(ctx) == nil
	var failed bool
	for _, item := range items {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(item.created) >= 24*time.Hour {
			log.Print("一批待投递的观测结果已过期，需核对采集覆盖")
		} else if !ready {
			failed = true
			continue
		} else if retry, e := o.deliver(ctx, item.b); e != nil {
			failed = true
			if retry {
				ready = false
			}
			continue
		}
		if e := o.pending.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(queueBucket).Delete(item.key) }); e != nil {
			return journalError
		}
	}
	if failed {
		return notDelivered
	}
	if !o.pending.any() {
		o.listener.Delivered()
	}
	return nil
}
func (o *observer) recoverLoop(ctx context.Context) {
	pause := 5 * time.Second
	for ctx.Err() == nil {
		if err := o.drain(ctx); err != nil {
			o.listener.DeliveryFailed()
			pause = min(5*time.Minute, pause*2)
		} else {
			pause = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}
