//go:build !darwin && !linux && !windows

package volume

import "fmt"

// Eject is not done here: backup-code says what to do instead.
func Eject(mount string) error {
	return fmt.Errorf("backup-code cannot eject disks here: unmount %s with your system's tools", mount)
}
