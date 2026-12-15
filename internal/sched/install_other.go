//go:build !darwin && !linux && !windows

package sched

import "errors"

func Install(string) (string, error) {
	return "", errors.New("no scheduler support on this system; run `bak backup --due` from cron")
}

func Uninstall() error { return nil }
