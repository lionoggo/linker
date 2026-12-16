package unlock

// SetTestReading sets testReading for a test; it returns the reset.
func SetTestReading(f func(slotsInUse int)) func() {
	testReading = f
	return func() { testReading = nil }
}
