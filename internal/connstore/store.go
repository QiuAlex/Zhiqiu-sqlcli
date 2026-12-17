// Package connstore persists saved MySQL connection profiles in an encrypted
// local cache file. Connection metadata and passwords are serialized to JSON,
// encrypted with AES-256-GCM, and written atomically with mode 0600. The random
// master key lives in a separate 0600 key file in the same directory.
package connstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dataFileName = "connections.dat"
	keyFileName  = "secret.key"
	maxProfiles  = 30
	keySize      = 32
	fileVersion  = 1
)

// ValidationError reports invalid connection input.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// Input is the payload used to create or update a saved connection.
type Input struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Password     string `json:"password"`
	Database     string `json:"database"`
	TLS          string `json:"tls"`
	SavePassword bool   `json:"savePassword"`
}

// View is the public representation of a saved connection. It never contains
// the password; HasPassword only reports whether one is stored.
type View struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Database     string `json:"database"`
	TLS          string `json:"tls"`
	SavePassword bool   `json:"savePassword"`
	HasPassword  bool   `json:"hasPassword"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type storedProfile struct {
	ID           string `json:"id"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	User         string `json:"user"`
	Password     string `json:"password,omitempty"`
	Database     string `json:"database"`
	TLS          string `json:"tls"`
	SavePassword bool   `json:"savePassword"`
	UpdatedAt    int64  `json:"updatedAt"`
}

type fileData struct {
	Version     int             `json:"version"`
	Connections []storedProfile `json:"connections"`
}

// Store owns the in-memory profile map and its encrypted backing file.
type Store struct {
	mu          sync.Mutex
	dir         string
	key         []byte
	connections map[string]storedProfile
}

// Open loads or initializes the encrypted connection cache in dir.
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("connection store directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create connection store directory: %w", err)
	}

	dataPath := filepath.Join(dir, dataFileName)
	keyPath := filepath.Join(dir, keyFileName)

	dataBytes, err := os.ReadFile(dataPath)
	dataExists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read connection cache: %w", err)
	}

	keyBytes, err := os.ReadFile(keyPath)
	keyExists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read connection cache key: %w", err)
	}

	if keyExists && len(keyBytes) != keySize {
		return nil, fmt.Errorf("invalid connection cache key length: %d", len(keyBytes))
	}
	if dataExists && !keyExists {
		return nil, errors.New("encrypted connection cache exists but secret.key is missing")
	}
	if !keyExists {
		keyBytes = make([]byte, keySize)
		if _, err := rand.Read(keyBytes); err != nil {
			return nil, fmt.Errorf("generate connection cache key: %w", err)
		}
		if err := writeFileAtomic(keyPath, keyBytes, 0o600); err != nil {
			return nil, fmt.Errorf("write connection cache key: %w", err)
		}
	}

	store := &Store{
		dir:         dir,
		key:         keyBytes,
		connections: make(map[string]storedProfile),
	}
	if !dataExists {
		return store, nil
	}

	plaintext, err := decrypt(keyBytes, dataBytes)
	if err != nil {
		return nil, fmt.Errorf("decrypt connection cache: %w", err)
	}
	var data fileData
	if err := json.Unmarshal(plaintext, &data); err != nil {
		return nil, fmt.Errorf("parse connection cache: %w", err)
	}
	for _, profile := range data.Connections {
		normalized, err := normalizeStored(profile)
		if err != nil {
			continue
		}
		store.connections[normalized.ID] = normalized
	}
	return store, nil
}

// List returns saved connections ordered by most recently used first.
func (s *Store) List() ([]View, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	views := make([]View, 0, len(s.connections))
	for _, profile := range s.connections {
		views = append(views, viewOf(profile))
	}
	sort.Slice(views, func(i, j int) bool {
		return views[i].UpdatedAt > views[j].UpdatedAt
	})
	return views, nil
}

// Save creates or updates a connection and persists the encrypted cache.
func (s *Store) Save(input Input) (View, error) {
	profile, err := normalizeInput(input)
	if err != nil {
		return View{}, err
	}
	profile.ID = profileID(profile)
	profile.UpdatedAt = time.Now().UnixMilli()

	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]storedProfile, len(s.connections)+1)
	for id, existing := range s.connections {
		next[id] = existing
	}
	next[profile.ID] = profile
	trimMap(next)
	if err := s.persistLocked(next); err != nil {
		return View{}, err
	}
	s.connections = next
	return viewOf(profile), nil
}

// Password returns the saved password for a connection id. It returns
// found=false when the connection does not exist. Unstored passwords are
// returned as an empty string.
func (s *Store) Password(id string) (password string, found bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	profile, ok := s.connections[id]
	if !ok {
		return "", false, nil
	}
	if !profile.SavePassword {
		return "", true, nil
	}
	return profile.Password, true, nil
}

// Delete removes a saved connection and reports whether it existed.
func (s *Store) Delete(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.connections[id]; !ok {
		return false, nil
	}
	next := make(map[string]storedProfile, len(s.connections))
	for existingID, existing := range s.connections {
		if existingID == id {
			continue
		}
		next[existingID] = existing
	}
	if err := s.persistLocked(next); err != nil {
		return false, err
	}
	s.connections = next
	return true, nil
}

func (s *Store) persistLocked(next map[string]storedProfile) error {
	profiles := make([]storedProfile, 0, len(next))
	for _, profile := range next {
		profiles = append(profiles, profile)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].UpdatedAt > profiles[j].UpdatedAt
	})
	raw, err := json.Marshal(fileData{Version: fileVersion, Connections: profiles})
	if err != nil {
		return fmt.Errorf("encode connection cache: %w", err)
	}
	encrypted, err := encrypt(s.key, raw)
	if err != nil {
		return fmt.Errorf("encrypt connection cache: %w", err)
	}
	if err := writeFileAtomic(filepath.Join(s.dir, dataFileName), encrypted, 0o600); err != nil {
		return fmt.Errorf("write connection cache: %w", err)
	}
	return nil
}

func normalizeInput(input Input) (storedProfile, error) {
	host := strings.TrimSpace(input.Host)
	if host == "" {
		host = "127.0.0.1"
	}
	if strings.ContainsAny(host, " \t\r\n/\\") {
		return storedProfile{}, &ValidationError{Field: "host", Message: "主机名无效"}
	}
	port := input.Port
	if port == 0 {
		port = 3306
	}
	if port < 1 || port > 65535 {
		return storedProfile{}, &ValidationError{Field: "port", Message: "端口必须在 1-65535 之间"}
	}
	user := strings.TrimSpace(input.User)
	if user == "" {
		return storedProfile{}, &ValidationError{Field: "user", Message: "用户名不能为空"}
	}
	if len(user) > 128 {
		return storedProfile{}, &ValidationError{Field: "user", Message: "用户名过长"}
	}
	database := strings.TrimSpace(input.Database)
	if len(database) > 128 {
		return storedProfile{}, &ValidationError{Field: "database", Message: "数据库名过长"}
	}
	tlsMode := strings.ToLower(strings.TrimSpace(input.TLS))
	if tlsMode == "" {
		tlsMode = "preferred"
	}
	switch tlsMode {
	case "preferred", "false", "true", "skip-verify":
	default:
		return storedProfile{}, &ValidationError{Field: "tls", Message: "TLS 模式无效"}
	}

	password := ""
	if input.SavePassword {
		password = input.Password
	}
	return storedProfile{
		Host:         host,
		Port:         port,
		User:         user,
		Password:     password,
		Database:     database,
		TLS:          tlsMode,
		SavePassword: input.SavePassword,
	}, nil
}

func normalizeStored(profile storedProfile) (storedProfile, error) {
	normalized, err := normalizeInput(Input{
		Host:         profile.Host,
		Port:         profile.Port,
		User:         profile.User,
		Password:     profile.Password,
		Database:     profile.Database,
		TLS:          profile.TLS,
		SavePassword: profile.SavePassword,
	})
	if err != nil {
		return storedProfile{}, err
	}
	normalized.ID = profileID(normalized)
	normalized.UpdatedAt = profile.UpdatedAt
	return normalized, nil
}

func profileID(profile storedProfile) string {
	parts := []string{
		profile.Host,
		strconv.Itoa(profile.Port),
		profile.User,
		profile.Database,
		profile.TLS,
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:16])
}

func viewOf(profile storedProfile) View {
	label := fmt.Sprintf("%s@%s:%d", profile.User, profile.Host, profile.Port)
	if profile.Database != "" {
		label += " / " + profile.Database
	}
	return View{
		ID:           profile.ID,
		Label:        label,
		Host:         profile.Host,
		Port:         profile.Port,
		User:         profile.User,
		Database:     profile.Database,
		TLS:          profile.TLS,
		SavePassword: profile.SavePassword,
		HasPassword:  profile.SavePassword,
		UpdatedAt:    profile.UpdatedAt,
	}
}

func trimMap(profiles map[string]storedProfile) {
	if len(profiles) <= maxProfiles {
		return
	}
	list := make([]storedProfile, 0, len(profiles))
	for _, profile := range profiles {
		list = append(list, profile)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].UpdatedAt > list[j].UpdatedAt
	})
	for _, profile := range list[maxProfiles:] {
		delete(profiles, profile.ID)
	}
}

func encrypt(key, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)
	out := make([]byte, 0, len(nonce)+len(ciphertext))
	out = append(out, nonce...)
	out = append(out, ciphertext...)
	return out, nil
}

func decrypt(key, blob []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(blob) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("encrypted data is too short")
	}
	nonce := blob[:gcm.NonceSize()]
	ciphertext := blob[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, nil)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".sqlclient-*.tmp")
	if err != nil {
		return err
	}
	tempPath := file.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tempPath)
		}
	}()

	if err := file.Chmod(perm); err != nil {
		_ = file.Close()
		return err
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	committed = true
	return nil
}
