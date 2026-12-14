// Copyright Red Hat
// SPDX-License-Identifier: Apache-2.0

package seaplane

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// tokenMinRemaining is how much life a cached token must have left, after the
// expiry skew, to be reused. It keeps the plugin from handing kubectl a token
// that would need replacing again within seconds.
const tokenMinRemaining = time.Minute

// TokenCache holds one hosted-cluster login token on disk, so that the
// kubectl commands run within a token's lifetime share it.
//
// A token is a bearer credential for the cluster, so the file is readable only
// by its owner. The key includes the caller's ARN: a change of AWS identity
// never reuses a token minted for another one.
type TokenCache struct {
	path string
	now  func() time.Time
}

// DefaultTokenCacheDir is where cluster tokens are cached: under the user's
// cache directory as the operating system defines it (os.UserCacheDir).
func DefaultTokenCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("locate the user cache directory for the token cache: %w", err)
	}
	return filepath.Join(base, "rosa", "cluster-tokens"), nil
}

// NewTokenCache returns the cache entry for one cluster as seen by one caller
// through one Platform API endpoint.
func NewTokenCache(dir, apiURL, region, callerARN, cluster string) *TokenCache {
	key := sha256.Sum256([]byte(strings.Join([]string{apiURL, region, callerARN, cluster}, "\x00")))
	return &TokenCache{path: filepath.Join(dir, hex.EncodeToString(key[:])+".json"), now: time.Now}
}

// NewDefaultTokenCache is NewTokenCache in DefaultTokenCacheDir. It returns nil,
// meaning no caching, when there is no user cache directory to cache in.
func NewDefaultTokenCache(apiURL, region, callerARN, cluster string) *TokenCache {
	dir, err := DefaultTokenCacheDir()
	if err != nil {
		return nil
	}
	return NewTokenCache(dir, apiURL, region, callerARN, cluster)
}

// Load returns the cached token if it is still worth using. Any problem
// reading it is a cache miss: the caller requests a new token.
func (c *TokenCache) Load() (ClusterLoginToken, bool) {
	if c == nil {
		return ClusterLoginToken{}, false
	}
	data, err := os.ReadFile(c.path)
	if err != nil {
		return ClusterLoginToken{}, false
	}
	var token ClusterLoginToken
	if err := json.Unmarshal(data, &token); err != nil || token.Token == "" {
		return ClusterLoginToken{}, false
	}
	if !usable(token, c.now()) {
		return ClusterLoginToken{}, false
	}
	return token, true
}

// Store replaces the cached token. The file is written beside its final name
// and renamed into place, so a concurrent kubectl never reads half of it. A
// failure to clean up the temporary file is reported with the original error.
func (c *TokenCache) Store(token ClusterLoginToken) (err error) {
	if c == nil {
		return nil
	}
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".token-*")
	if err != nil {
		return err
	}
	defer func() {
		// After a successful rename the temporary name no longer exists.
		if removeErr := os.Remove(file.Name()); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	if err := file.Chmod(0o600); err != nil {
		return errors.Join(err, file.Close())
	}
	if _, err := file.Write(data); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), c.path)
}
