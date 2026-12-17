package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var generate, noPassword bool
	cmd := &cobra.Command{
		Use:   "init <storage>",
		Short: "Set a storage up: with a password, or without one",
		Long: `With a password, the backups are encrypted: only you can read them. The
password goes to the system keyring (the macOS Keychain, Windows Credential
Manager or the Secret Service on Linux). Keep a copy in a password manager:
without it nobody can read the backups, you included.

Without a password, anyone with the storage can read the backups; a set
with "requires_encrypted": true cannot go there. The choice is saved in the
config as the storage's "encrypted". The Disks tab of the dashboard sets
disks up the same way (i).`,
		Example: `backup-code init {storage}  # asks: encrypted or not, then the password
backup-code init {storage} --no-password
backup-code init {storage} --generate  # makes a strong password and prints it once`,
		Args: needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			name := args[0]
			if _, ok := c.Storages[name]; !ok {
				return fmt.Errorf("no storage called %q in %s (have: %s); add it there first",
					name, cfg.Path(), strings.Join(c.StorageNames(), ", "))
			}
			fromEnv := cfg.Env("PASSWORD") != ""
			if sets := ops.RequireEncrypted(c, name); len(sets) > 0 && !noPassword {
				fmt.Printf("Storage %s is encrypted: set %s requires it.\n\n", name, strings.Join(sets, ", "))
			} else if !noPassword && !generate && !fromEnv {
				if noPassword, err = askEncrypt(name); err != nil {
					return err
				}
			}
			if noPassword {
				loc, err := ops.InitOpen(cmd.Context(), c, name)
				if err != nil {
					return err
				}
				fmt.Printf("set up without a password at %s\n", loc)
				return ops.RecordEncrypted(name, false)
			}
			var pw string
			switch {
			case fromEnv:
				pw = cfg.Env("PASSWORD")
			case generate:
				b := make([]byte, 24)
				_, _ = rand.Read(b)
				pw = base64.RawURLEncoding.EncodeToString(b)
			default:
				if pw, err = askPassword(); err != nil {
					return err
				}
			}
			loc, err := ops.Init(cmd.Context(), c, name, pw)
			if err != nil {
				return err
			}
			fmt.Printf("set up with a password at %s\n", loc)
			if err := ops.RecordEncrypted(name, true); err != nil {
				return err
			}
			if fromEnv {
				fmt.Println("password taken from BACKUP_CODE_PASSWORD; not saved to the keyring")
			} else if err := cfg.StorePassword(name, pw); err != nil {
				fmt.Printf("WARNING: could not save the password to the keyring: %v\n", err)
			} else {
				fmt.Printf("password saved to the keyring (service %s, account %s)\n", cfg.Name, name)
			}
			if generate {
				fmt.Printf("\n  password: %s\n\nSave it in your password manager now; it is shown only once.\n", pw)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&noPassword, "no-password", false, "no encryption: anyone with the storage can read the backups")
	cmd.Flags().BoolVar(&generate, "generate", false, "generate a strong password and print it once")
	root.AddCommand(cmd)
}

// askEncrypt asks whether the storage gets a password; true means none.
func askEncrypt(name string) (none bool, err error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false, errors.New("no terminal to ask: use --no-password, --generate or set BACKUP_CODE_PASSWORD")
	}
	fmt.Printf("Set up storage %s\n", name)
	fmt.Println("  1. Encrypted (with password)")
	fmt.Println("  2. Not encrypted (no password)")
	fmt.Print("1 or 2: ")
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.TrimSpace(line) {
	case "1":
		fmt.Println()
		return false, nil
	case "2":
		return true, nil
	}
	return false, errors.New("answer 1 or 2")
}

func askPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("no terminal to ask for a password: use --generate or set BACKUP_CODE_PASSWORD")
	}
	fmt.Println("The password, kept in the keyring. Keep a copy in your password manager too:")
	fmt.Println("without it nobody can read the backups, you included.")
	fmt.Print("password: ")
	a, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	fmt.Print("again: ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	if err := cfg.PasswordProblem(string(a), string(b)); err != nil {
		return "", err
	}
	return string(a), nil
}
