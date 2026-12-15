//go:build !darwin && !linux && !windows

package volume

import "fmt"

func scan() []Info { return nil }

// Inspect is not supported on this system.
func Inspect(path string) (Info, error) {
	return Info{}, fmt.Errorf("disk detection is not supported on this system")
}
