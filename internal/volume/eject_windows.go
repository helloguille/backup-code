package volume

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Eject ejects the drive mounted at mount, as Explorer's Eject does, so it
// can be unplugged.
func Eject(mount string) error {
	drive := strings.TrimRight(filepath.VolumeName(mount), `\`)
	script := fmt.Sprintf(`(New-Object -ComObject Shell.Application).Namespace(17).ParseName('%s').InvokeVerb('Eject')`, drive)
	out, err := exec.Command("powershell", "-NoProfile", "-Command", script).CombinedOutput()
	Forget()
	if err != nil {
		return fmt.Errorf("the drive could not be ejected (a program may be using it): %s", strings.TrimSpace(string(out)))
	}
	return nil
}
