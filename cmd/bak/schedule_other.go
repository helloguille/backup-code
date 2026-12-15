//go:build !darwin && !linux && !windows

package main

import "errors"

func installSchedule(string) (string, error) {
	return "", errors.New("no scheduler support on this system; run `bak backup --due` from cron")
}

func uninstallSchedule() error { return nil }
