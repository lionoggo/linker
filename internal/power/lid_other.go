//go:build !darwin || ios

package power

type SystemSleep struct{}

func (SystemSleep) Read() (bool, error) { return false, ErrUnsupported }
func (SystemSleep) Write(bool) error    { return ErrUnsupported }
