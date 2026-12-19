package volume

import (
	"fmt"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Rename changes the label of the drive mounted at mount (E:\). It calls
// the system directly: a name never passes through a command line.
func Rename(mount, name string) error {
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(mount) + `\`)
	if err != nil {
		return err
	}
	label, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if err := windows.SetVolumeLabel(root, label); err != nil {
		return fmt.Errorf("the disk could not be renamed (it may need an administrator, or the name is too long for its filesystem): %w", err)
	}
	Forget()
	return nil
}
