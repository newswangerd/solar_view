package store

import (
	"fmt"
	"time"

	"gorm.io/gorm"
)

// schemaMigration records applied Go migrations.
type schemaMigration struct {
	Version   int   `gorm:"primaryKey"`
	AppliedAt int64 `gorm:"not null"`
}

func (schemaMigration) TableName() string { return "schema_migrations" }

// migration is a schema or data change that AutoMigrate cannot do on its
// own: renaming or dropping columns, changing types, backfilling data.
type migration struct {
	Version int
	Name    string
	Up      func(tx *gorm.DB) error
}

// migrations is the ordered list of explicit migrations. Append only; never
// edit or reorder an entry that has shipped. Each runs in its own
// transaction AFTER AutoMigrate, exactly once.
var migrations = []migration{
	// Example:
	// {Version: 1, Name: "rename foo to bar", Up: func(tx *gorm.DB) error {
	//     return tx.Migrator().RenameColumn(&someRecord{}, "foo", "bar")
	// }},
}

// migrate runs AutoMigrate for every record type, then any explicit
// migrations that have not been applied yet.
func (s *Store) migrate() error {
	if err := s.db.AutoMigrate(&schemaMigration{}); err != nil {
		return fmt.Errorf("migrating schema_migrations: %w", err)
	}
	if err := s.db.AutoMigrate(allRecords...); err != nil {
		return fmt.Errorf("auto-migrating schema: %w", err)
	}
	for _, m := range migrations {
		var count int64
		if err := s.db.Model(&schemaMigration{}).Where("version = ?", m.Version).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			continue
		}
		err := s.db.Transaction(func(tx *gorm.DB) error {
			if err := m.Up(tx); err != nil {
				return err
			}
			return tx.Create(&schemaMigration{Version: m.Version, AppliedAt: time.Now().UnixMilli()}).Error
		})
		if err != nil {
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
	}
	return nil
}
