package web

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	hashRounds  = 600_000
	sessionTime = 12 * time.Hour
	maxSessions = 20
	freeTries   = 5
	lockTime    = time.Minute
)

// MinPassword is the shortest password HashPassword takes.
const MinPassword = 12

// HashPassword returns "pbkdf2-sha256$<rounds>$<salt>$<hash>".
func HashPassword(password string) (string, error) {
	if len(password) < MinPassword {
		return "", fmt.Errorf("the password needs at least %d characters", MinPassword)
	}
	return hash(password, hashRounds)
}

func hash(password string, rounds int) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	h, err := pbkdf2.Key(sha256.New, password, salt, rounds, 32)
	if err != nil {
		return "", err
	}
	e := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", rounds, e(salt), e(h)), nil
}

type passwordHash struct {
	rounds     int
	salt, hash []byte
}

func parseHash(s string) (p passwordHash, err error) {
	f := strings.Split(strings.TrimSpace(s), "$")
	bad := errors.New("the password file is not valid: run cloudmon set-password")
	if len(f) != 4 || f[0] != "pbkdf2-sha256" {
		return p, bad
	}
	var e1, e2, e3 error
	p.rounds, e1 = strconv.Atoi(f[1])
	p.salt, e2 = base64.RawStdEncoding.DecodeString(f[2])
	p.hash, e3 = base64.RawStdEncoding.DecodeString(f[3])
	if errors.Join(e1, e2, e3) != nil || p.rounds < 1 || p.rounds > 10_000_000 || len(p.salt) < 8 || len(p.hash) != 32 {
		return p, bad
	}
	return p, nil
}

func (p passwordHash) matches(password string) bool {
	h, err := pbkdf2.Key(sha256.New, password, p.salt, p.rounds, len(p.hash))
	return err == nil && subtle.ConstantTimeCompare(h, p.hash) == 1
}

// auth is one password and its sessions, in memory. Everybody comes from the
// loopback address, so failed tries are counted for all together.
type auth struct {
	hash passwordHash
	now  func() time.Time

	try sync.Mutex // one password check at a time: each costs CPU

	mu       sync.Mutex
	sessions map[[32]byte]time.Time // hash of the token -> end
	failed   int
	locked   time.Time
}

var errLocked = errors.New("Too many failed tries. Wait a minute.")
var errPassword = errors.New("That password is wrong.")

func (a *auth) login(password string) (token string, err error) {
	a.try.Lock()
	defer a.try.Unlock()
	a.mu.Lock()
	locked := a.now().Before(a.locked)
	a.mu.Unlock()
	if locked {
		return "", errLocked
	}
	ok := len(password) <= 1024 && a.hash.matches(password)
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ok {
		if a.failed++; a.failed >= freeTries {
			a.locked = a.now().Add(lockTime)
		}
		return "", errPassword
	}
	a.failed = 0
	for k, end := range a.sessions {
		if !a.now().Before(end) {
			delete(a.sessions, k)
		}
	}
	if len(a.sessions) >= maxSessions {
		clear(a.sessions)
	}
	token = rand.Text()
	a.sessions[sha256.Sum256([]byte(token))] = a.now().Add(sessionTime)
	return token, nil
}

func (a *auth) valid(token string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	end, ok := a.sessions[sha256.Sum256([]byte(token))]
	return ok && a.now().Before(end)
}

func (a *auth) logout(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sha256.Sum256([]byte(token)))
}
