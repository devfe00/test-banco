//go:build windows

package engine

import "os"

func syncDir(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		return err
	}
	return nil
}
