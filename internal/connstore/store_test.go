package connstore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreEncryptsFileAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	password := "s3cret-密码-!@#"
	view, err := store.Save(Input{
		Host:         "db.internal",
		Port:         3307,
		User:         "alice",
		Password:     password,
		Database:     "appdb",
		TLS:          "false",
		SavePassword: true,
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if view.ID == "" || view.Label != "alice@db.internal:3307 / appdb" {
		t.Fatalf("unexpected view: %+v", view)
	}
	if !view.SavePassword || !view.HasPassword {
		t.Fatalf("expected password flags, got %+v", view)
	}

	keyBytes, err := os.ReadFile(filepath.Join(dir, keyFileName))
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	if len(keyBytes) != keySize {
		t.Fatalf("key length = %d, want %d", len(keyBytes), keySize)
	}

	dataBytes, err := os.ReadFile(filepath.Join(dir, dataFileName))
	if err != nil {
		t.Fatalf("read data: %v", err)
	}
	for _, secret := range []string{password, "密码", "db.internal", "alice", "appdb", "secret.key"} {
		if bytes.Contains(dataBytes, []byte(secret)) {
			t.Fatalf("encrypted cache leaked plaintext %q", secret)
		}
	}

	views, err := store.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(views) != 1 || views[0].ID != view.ID {
		t.Fatalf("unexpected list: %+v", views)
	}

	got, found, err := store.Password(view.ID)
	if err != nil || !found || got != password {
		t.Fatalf("Password = %q, found=%v, err=%v", got, found, err)
	}

	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	got, found, err = reopened.Password(view.ID)
	if err != nil || !found || got != password {
		t.Fatalf("reopened Password = %q, found=%v, err=%v", got, found, err)
	}
	views, err = reopened.List()
	if err != nil || len(views) != 1 || views[0].Label != view.Label {
		t.Fatalf("reopened List = %+v, err=%v", views, err)
	}
}

func TestStoreSavePasswordFlagClearsPassword(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	base := Input{
		Host:         "db.internal",
		Port:         3306,
		User:         "alice",
		Password:     "first-secret",
		Database:     "",
		TLS:          "preferred",
		SavePassword: false,
	}
	view, err := store.Save(base)
	if err != nil {
		t.Fatalf("Save without password: %v", err)
	}
	if view.SavePassword || view.HasPassword {
		t.Fatalf("unexpected password flags: %+v", view)
	}
	if pwd, found, err := store.Password(view.ID); err != nil || !found || pwd != "" {
		t.Fatalf("password without save = %q found=%v err=%v", pwd, found, err)
	}

	withPassword := base
	withPassword.Password = "second-secret"
	withPassword.SavePassword = true
	updated, err := store.Save(withPassword)
	if err != nil {
		t.Fatalf("Save with password: %v", err)
	}
	if updated.ID != view.ID {
		t.Fatalf("id changed: %q -> %q", view.ID, updated.ID)
	}
	if pwd, found, err := store.Password(updated.ID); err != nil || !found || pwd != "second-secret" {
		t.Fatalf("saved password = %q found=%v err=%v", pwd, found, err)
	}

	clearedInput := base
	clearedInput.Password = "ignored"
	clearedInput.SavePassword = false
	cleared, err := store.Save(clearedInput)
	if err != nil {
		t.Fatalf("clear password: %v", err)
	}
	if cleared.ID != view.ID || cleared.HasPassword {
		t.Fatalf("unexpected cleared view: %+v", cleared)
	}
	if pwd, found, err := store.Password(view.ID); err != nil || !found || pwd != "" {
		t.Fatalf("cleared password = %q found=%v err=%v", pwd, found, err)
	}
}

func TestStoreDeleteAndPersistence(t *testing.T) {
	dir := t.TempDir()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	view, err := store.Save(Input{Host: "h1", User: "u1", SavePassword: true, Password: "p1"})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := store.Save(Input{Host: "h2", User: "u2", SavePassword: true, Password: "p2"}); err != nil {
		t.Fatalf("Save second: %v", err)
	}
	deleted, err := store.Delete(view.ID)
	if err != nil || !deleted {
		t.Fatalf("Delete = %v, err = %v", deleted, err)
	}
	if deleted, err := store.Delete(view.ID); err != nil || deleted {
		t.Fatalf("second Delete = %v, err = %v", deleted, err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	views, err := reopened.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(views) != 1 || views[0].User != "u2" {
		t.Fatalf("unexpected views after reopen: %+v", views)
	}
	if pwd, found, err := reopened.Password(views[0].ID); err != nil || !found || pwd != "p2" {
		t.Fatalf("reopened password = %q found=%v err=%v", pwd, found, err)
	}
}

func TestStoreValidation(t *testing.T) {
	store, err := Open(t.TempDir())
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	cases := []struct {
		name  string
		input Input
	}{
		{name: "empty user", input: Input{Host: "h", User: ""}},
		{name: "bad port", input: Input{User: "u", Port: 70000}},
		{name: "bad tls", input: Input{User: "u", TLS: "weird"}},
		{name: "bad host", input: Input{User: "u", Host: "db host"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := store.Save(tc.input)
			var verr *ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("Save error = %v, want *ValidationError", err)
			}
		})
	}
}

func TestStoreOpenErrors(t *testing.T) {
	t.Run("missing key with encrypted data", func(t *testing.T) {
		dir := t.TempDir()
		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := store.Save(Input{Host: "h", User: "u", SavePassword: true, Password: "p"}); err != nil {
			t.Fatalf("Save: %v", err)
		}
		if err := os.Remove(filepath.Join(dir, keyFileName)); err != nil {
			t.Fatalf("remove key: %v", err)
		}
		if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "secret.key") {
			t.Fatalf("Open error = %v, want missing key error", err)
		}
	})

	t.Run("corrupt data", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := Open(dir); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, dataFileName), []byte("not encrypted data"), 0o600); err != nil {
			t.Fatalf("write corrupt data: %v", err)
		}
		if _, err := Open(dir); err == nil {
			t.Fatal("Open corrupt data succeeded")
		}
	})
}
