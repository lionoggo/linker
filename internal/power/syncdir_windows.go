package power

// The lid journal is used only by the macOS Helper. Windows does not
// support fsync on a directory handle opened by os.Open.
func syncDirectory(string) error { return nil }
