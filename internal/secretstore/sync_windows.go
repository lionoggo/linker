package secretstore

// syncDir is a no-op: Windows has no way to sync a folder.
func syncDir(string) error { return nil }
