//go:build !darwin && !linux && !windows

package sched

func query() Status { return Status{Where: "cron (backup-code backup --due)"} }

func installedFile() string { return "" }
