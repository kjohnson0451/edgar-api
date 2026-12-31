package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// apiClient is one named caller and the SHA-256 hash of its API key.
type apiClient struct {
	name    string
	keyHash [sha256.Size]byte
}

// APIKeys holds every client allowed to use the API. It never holds a key
// itself, only hashes. See ADR-0013.
type APIKeys struct {
	clients []apiClient
}

// ParseAPIKeys reads comma-separated "name=<sha256 hex>" entries.
//
// Errors identify an entry by position, not content, because a
// misconfigured entry could contain an actual key.
func ParseAPIKeys(text string) (*APIKeys, error) {
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("no API keys configured")
	}

	keys := &APIKeys{}
	for i, entry := range strings.Split(text, ",") {
		position := i + 1

		name, hashText, found := strings.Cut(strings.TrimSpace(entry), "=")
		if !found || name == "" {
			return nil, fmt.Errorf("entry %d: want name=<sha256 hex>", position)
		}
		hash, err := hex.DecodeString(hashText)
		if err != nil || len(hash) != sha256.Size {
			return nil, fmt.Errorf("entry %d: hash must be %d hex characters", position, hex.EncodedLen(sha256.Size))
		}

		client := apiClient{name: name, keyHash: [sha256.Size]byte(hash)}
		for _, existing := range keys.clients {
			if existing.name == client.name {
				return nil, fmt.Errorf("entry %d: duplicate client name", position)
			}
			// Two clients sharing a key couldn't be told apart in logs, and
			// revoking one wouldn't stop the other.
			if existing.keyHash == client.keyHash {
				return nil, fmt.Errorf("entry %d: duplicate key hash", position)
			}
		}
		keys.clients = append(keys.clients, client)
	}
	return keys, nil
}

// ClientName returns the name of the client that key belongs to, or false if
// no client has that key.
//
// It compares every hash in constant time and doesn't stop at a match, so
// response time says nothing about the configured keys.
func (k *APIKeys) ClientName(key string) (string, bool) {
	keyHash := sha256.Sum256([]byte(key))

	name, found := "", false
	for _, client := range k.clients {
		if subtle.ConstantTimeCompare(keyHash[:], client.keyHash[:]) == 1 {
			name, found = client.name, true
		}
	}
	return name, found
}
