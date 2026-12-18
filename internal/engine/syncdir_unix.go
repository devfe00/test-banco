//go:build unix

package engine

import (
	"fmt"
	"os"
)

// syncDir faz fsync do diretório dir, para que a criação, remoção ou renomeação de
// arquivos nele sobreviva a uma queda de energia (necessário no Linux e no macOS).
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("engine: abrindo diretório para sync: %w", err)
	}
	defer d.Close()

	if err := d.Sync(); err != nil {
		return fmt.Errorf("engine: fsync no diretório: %w", err)
	}
	return nil
}
