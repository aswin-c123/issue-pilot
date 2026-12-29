// Package auth handles passwords, secret links and login limits.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/argon2"
)

// Argon2id is slow and uses memory on purpose, so guessing passwords from a stolen database is expensive.
const (
	memory  = 19 * 1024 // KiB
	passes  = 2
	threads = 1
)

var slots = make(chan struct{}, 8) // at most 8 at once, so many logins cannot use up the memory

func hash(password string, salt []byte) []byte {
	slots <- struct{}{}
	defer func() { <-slots }()
	return argon2.IDKey([]byte(password), salt, passes, memory, threads, 32)
}

func HashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	enc := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memory, passes, threads, enc(salt), enc(hash(password, salt)))
}

// noUser is checked when the username does not exist, so that answer takes as long as a wrong password.
var noUser = HashPassword(rand.Text())

func CheckPassword(password, stored string) bool {
	exists := stored != ""
	if !exists {
		stored = noUser
	}
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", memory, passes, threads) {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	same := subtle.ConstantTimeCompare(hash(password, salt), want) == 1
	return exists && err1 == nil && err2 == nil && same
}

// NewToken makes a random secret for a session or a link. We store only its hash.
func NewToken() (token string, hash []byte) {
	token = rand.Text()
	return token, HashToken(token)
}

func HashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

const window = 15 * time.Minute

// Limiter counts failed logins in Redis, so the limit holds even with several servers.
type Limiter struct{ Redis *redis.Client }

// Allow counts one try and says whether it may go ahead.
func (l Limiter) Allow(ctx context.Context, key string, max int64) (bool, error) {
	key = "tries:" + key
	pipe := l.Redis.TxPipeline()
	count := pipe.Incr(ctx, key)
	pipe.ExpireNX(ctx, key, window)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, err
	}
	return count.Val() <= max, nil
}

func (l Limiter) Reset(ctx context.Context, key string) { l.Redis.Del(ctx, "tries:"+key) }
