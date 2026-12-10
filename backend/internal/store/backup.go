package store

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backup writes a consistent copy of the database to dir/labhub-YYYYMMDD.db
// (at most one per day) and keeps the newest `keep` copies. It is safe while
// the hub is running: SQLite's VACUUM INTO reads a transaction snapshot.
func (s *Store) Backup(ctx context.Context, dir string, keep int) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "labhub-"+time.Now().Format("20060102")+".db")
	if _, err := os.Stat(path); err == nil {
		return "", nil // today's backup exists
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM INTO ?`, path); err != nil {
		return "", err
	}
	os.Chmod(path, 0o600)

	old, _ := filepath.Glob(filepath.Join(dir, "labhub-*.db"))
	sort.Strings(old) // dates sort as text
	for len(old) > keep {
		if strings.HasSuffix(old[0], ".db") {
			os.Remove(old[0])
		}
		old = old[1:]
	}
	return path, nil
}
