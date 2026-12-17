package volume

import (
	"fmt"
	"os/exec"
	"strings"
)

// Eject unmounts the disk mounted at mount and powers it off, with
// udisksctl (no root needed), so it can be unplugged.
func Eject(mount string) error {
	src, err := exec.Command("findmnt", "-n", "-o", "SOURCE", "--target", mount).Output()
	if err != nil {
		return fmt.Errorf("%s is not mounted", mount)
	}
	dev := strings.TrimSpace(string(src))
	defer Forget()
	if out, err := exec.Command("udisksctl", "unmount", "-b", dev).CombinedOutput(); err != nil {
		return fmt.Errorf("the disk could not be ejected (a program may be using it): %s", strings.TrimSpace(string(out)))
	}
	_ = exec.Command("udisksctl", "power-off", "-b", dev).Run() // unmounted is enough to unplug
	return nil
}
