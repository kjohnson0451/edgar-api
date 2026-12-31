package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func hashHex(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func TestAPIKeys_ClientName(t *testing.T) {
	// The spaces and newline are what a hand-edited Secret might contain.
	keys, err := ParseAPIKeys("alice=" + hashHex("alice-key") + ", bob=" + hashHex("bob-key") + "\n")
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		key       string
		wantName  string
		wantFound bool
	}{
		{"alice-key", "alice", true},
		{"bob-key", "bob", true},
		{"unknown", "", false},
		{"", "", false},
		{hashHex("alice-key"), "", false}, // a leaked hash isn't a key
	}
	for _, tt := range tests {
		name, found := keys.ClientName(tt.key)
		if name != tt.wantName || found != tt.wantFound {
			t.Errorf("ClientName(%q) = %q, %v; want %q, %v", tt.key, name, found, tt.wantName, tt.wantFound)
		}
	}
}

func TestParseAPIKeys_Invalid(t *testing.T) {
	hash := hashHex("key")
	tests := map[string]string{
		"empty":          "",
		"only spaces":    " \n",
		"no name":        "=" + hash,
		"no separator":   hash,
		"not hex":        "alice=" + strings.Repeat("z", 64),
		"wrong length":   "alice=" + hash[:62],
		"trailing comma": "alice=" + hash + ",",
		"duplicate name": "alice=" + hash + ",alice=" + hashHex("other"),
		"duplicate hash": "alice=" + hash + ",bob=" + hash,
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ParseAPIKeys(text)
			if err == nil {
				t.Fatal("want an error")
			}
			if strings.Contains(err.Error(), hash[:62]) {
				t.Errorf("error contains the hash: %v", err)
			}
		})
	}
}
