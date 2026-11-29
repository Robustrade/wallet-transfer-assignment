package migrations

import "testing"

func TestLoadMigrationsReturnsOrderedVersions(t *testing.T) {
	loaded, err := loadMigrations()
	if err != nil {
		t.Fatalf("loadMigrations() error = %v", err)
	}
	if len(loaded) != 10 {
		t.Fatalf("migration count = %d, want 10", len(loaded))
	}
	for i, current := range loaded {
		wantVersion := int64(i + 1)
		if current.version != wantVersion {
			t.Errorf("migration %q version = %d, want %d", current.name, current.version, wantVersion)
		}
		if len(current.checksum) != 32 {
			t.Errorf("migration %q checksum length = %d, want 32", current.name, len(current.checksum))
		}
	}
}

func TestMigrationVersionRejectsInvalidNames(t *testing.T) {
	for _, name := range []string{
		"000000_initial.sql",
		"000001.sql",
		"1_initial.sql",
		"000001_.sql",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := migrationVersion(name); err == nil {
				t.Fatalf("migrationVersion(%q) error = nil, want error", name)
			}
		})
	}
}
