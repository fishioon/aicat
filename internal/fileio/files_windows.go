package fileio

import "os"

const readFlags = os.O_RDONLY

// Windows cannot flush directory handles. Callers still sync file contents
// before closing and renaming them; directory crash durability is OS-managed.
func SyncDir(string) error { return nil }
