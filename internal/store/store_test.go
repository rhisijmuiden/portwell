package store

import (
	"context"
	"errors"
	"testing"
)

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, "sqlite", "", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.GetSetting(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	for _, v := range []string{"a", "b"} {
		if err := s.SetSetting(ctx, "x", v); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := s.GetSetting(ctx, "x"); v != "b" {
		t.Fatalf("got %q", v)
	}
}

func TestPlaceholderRewrite(t *testing.T) {
	s := &Store{driver: "postgres"}
	if got := s.q("a = ? AND b = ?"); got != "a = $1 AND b = $2" {
		t.Fatalf("got %q", got)
	}
}
