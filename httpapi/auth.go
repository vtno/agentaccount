package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"

	"agentaccount/party"
)

type Authenticator interface {
	Actor(token string) (party.Actor, bool)
}

type DemoAuth struct {
	actors map[string]party.Actor
}

func NewDemoAuth(actors map[string]party.Actor) *DemoAuth {
	copyOfActors := make(map[string]party.Actor, len(actors))
	for token, actor := range actors {
		copyOfActors[token] = actor
	}
	return &DemoAuth{actors: copyOfActors}
}

func (a *DemoAuth) Actor(token string) (party.Actor, bool) {
	actor, ok := a.actors[token]
	return actor, ok
}

type session struct {
	actor party.Actor
	csrf  string
}

type sessionStore struct {
	mu       sync.RWMutex
	sessions map[string]session
}

func (s *sessionStore) create(actor party.Actor) (string, string, error) {
	token, err := randomToken()
	if err != nil {
		return "", "", err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]session{}
	}
	s.sessions[token] = session{actor: actor, csrf: csrf}
	return token, csrf, nil
}

func (s *sessionStore) get(token string) (session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.sessions[token]
	return session, ok
}

func (s *sessionStore) delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, token)
}

func randomToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

func bearerToken(header string) string {
	parts := strings.SplitN(header, " ", 2)
	if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		return strings.TrimSpace(parts[1])
	}
	return ""
}
