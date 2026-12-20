package connstore

import (
	"errors"
	"testing"
)

func TestStoreSavesRedisProfiles(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	// Redis defaults: port 6379, TLS false, DB 0, optional user.
	view, err := store.Save(Input{Kind: "redis", Host: "cache.local"})
	if err != nil {
		t.Fatalf("Save redis defaults: %v", err)
	}
	if view.Kind != "redis" || view.Port != 6379 || view.TLS != "false" ||
		view.Database != "0" || view.User != "" || view.Label != "Redis · cache.local:6379 / db0" {
		t.Fatalf("unexpected redis view: %+v", view)
	}

	view, err = store.Save(Input{
		Kind:         "redis",
		Host:         "cache.local",
		Port:         6380,
		User:         "alice",
		Password:     "redis-secret",
		Database:     "db2",
		TLS:          "true",
		SavePassword: true,
	})
	if err != nil {
		t.Fatalf("Save redis: %v", err)
	}
	if view.Kind != "redis" || view.Label != "Redis · alice@cache.local:6380 / db2" || !view.HasPassword {
		t.Fatalf("unexpected redis view: %+v", view)
	}
	password, found, err := store.Password(view.ID)
	if err != nil || !found || password != "redis-secret" {
		t.Fatalf("Password mismatch: got %q found=%v err=%v", password, found, err)
	}

	if _, err := store.Save(Input{Kind: "redis", Host: "cache.local", Database: "not-a-db"}); err == nil {
		t.Fatal("invalid redis database must be rejected")
	} else {
		var verr *ValidationError
		if !errors.As(err, &verr) {
			t.Fatalf("error = %v, want *ValidationError", err)
		}
	}
}

func TestStoreSeparatesMySQLAndRedisProfiles(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	mysqlView, err := store.Save(Input{
		Kind:     "mysql",
		Host:     "shared.local",
		Port:     6379,
		User:     "default",
		Database: "0",
		TLS:      "false",
	})
	if err != nil {
		t.Fatalf("Save mysql: %v", err)
	}
	redisView, err := store.Save(Input{
		Kind:     "redis",
		Host:     "shared.local",
		Port:     6379,
		User:     "default",
		Database: "0",
		TLS:      "false",
	})
	if err != nil {
		t.Fatalf("Save redis: %v", err)
	}
	if mysqlView.ID == redisView.ID {
		t.Fatal("mysql and redis profiles must have different ids")
	}
	views, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(views) != 2 {
		t.Fatalf("List returned %d profiles, want 2: %+v", len(views), views)
	}
	kinds := map[string]bool{}
	for _, view := range views {
		kinds[view.Kind] = true
	}
	if !kinds["mysql"] || !kinds["redis"] {
		t.Fatalf("expected both kinds, got %+v", views)
	}
}

func TestStoreLegacyProfileDefaultsToMySQL(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	view, err := store.Save(Input{Host: "db.local", User: "root"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if view.Kind != "mysql" || view.Port != 3306 || view.TLS != "preferred" {
		t.Fatalf("legacy profile defaults: %+v", view)
	}
}
