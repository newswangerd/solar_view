package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestOpenMigratesIdempotently(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	has, err := s.HasUser(ctx)
	if err != nil || has {
		t.Fatalf("HasUser = %v, %v; want false, nil", has, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("second open: %v", err)
	}
	defer s.Close()

	for _, rec := range allRecords {
		if !s.DB().Migrator().HasTable(rec) {
			t.Errorf("missing table for %T", rec)
		}
	}
}

func TestCascadeDeletesProfiles(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	db := s.DB()
	if err := db.Create(&powerPlantRecord{ID: "p1", Name: "Cabin", ConfigJSON: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&loadProfileRecord{ID: "lp1", PowerPlantID: "p1", Name: "EV", Priority: 1, ConfigJSON: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&powerPlantRecord{ID: "p1"}).Error; err != nil {
		t.Fatal(err)
	}
	var n int64
	db.Model(&loadProfileRecord{}).Count(&n)
	if n != 0 {
		t.Fatalf("profiles after plant delete = %d, want 0 (foreign keys / cascade not working)", n)
	}
}
